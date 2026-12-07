package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

func passageFixture(hosts []string, searchDelay time.Duration, read researchTransport) *execution {
	var leads []string
	for i, hostname := range hosts {
		leads = append(leads, fmt.Sprintf(`{"full_name":"Rank %d","html_url":"https://%s/%d"}`, i+1, hostname, i+1))
	}
	return &execution{
		run: &record.Run{ID: "passage-test"},
		cp:  checkpoint{ResearchTemplate: research.Search{Providers: []string{"github"}}},
		group: &groupResearch{broker: &research.Broker{SearchEnabled: true, ReadEnabled: true, Client: &http.Client{
			Transport: researchTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.github.com" {
					time.Sleep(searchDelay)
					return researchResponse(r, "application/json", `{"items":[`+strings.Join(leads, ",")+`]}`), nil
				}
				return read(r)
			}),
		}}},
	}
}

func TestPassageReadsOverlapAcrossHostsWithinRankedSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delays := map[string]time.Duration{"/1": 8 * time.Second, "/2": 4 * time.Second, "/3": 2 * time.Second, "/4": 3 * time.Second, "/5": 1 * time.Second}
		start := time.Now()
		var mu sync.Mutex
		attempts := make(map[string]time.Duration)
		x := passageFixture([]string{"a.example", "a.example", "b.example", "c.example", "d.example", "e.example"}, 0,
			func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				attempts[r.URL.Path] = time.Since(start)
				mu.Unlock()
				time.Sleep(delays[r.URL.Path])
				resp := researchResponse(r, "text/plain", "Public original "+r.URL.Path)
				if r.URL.Path == "/1" || r.URL.Path == "/3" {
					resp.StatusCode = http.StatusForbidden
				}
				return resp, nil
			})
		got := x.retrievePublic(t.Context(), publicQuery{id: "researcher-1", terms: "public design"})
		// The same sequence takes 18s serially. Rank 2 must wait for rank 1
		// on the same host, while distinct hosts can overlap those 12s.
		if elapsed := time.Since(start); elapsed != 12*time.Second {
			t.Fatalf("passage reads took %s with attempts at %v", elapsed, attempts)
		}
		if len(attempts) != 5 || attempts["/1"] != 0 || attempts["/3"] != 0 || attempts["/4"] != 2*time.Second || attempts["/2"] != 8*time.Second || attempts["/5"] != 8*time.Second {
			t.Fatalf("unexpected ranked read schedule: %v", attempts)
		}
		if len(got.search.Issues) != 2 || !strings.HasPrefix(got.search.Issues[0], "Could not open Rank 1:") || !strings.HasPrefix(got.search.Issues[1], "Could not open Rank 3:") {
			t.Fatalf("unexpected ranked issues: %v", got.search.Issues)
		}
		for i, p := range got.passages {
			want := ""
			if i == 1 || i == 3 || i == 4 {
				want = fmt.Sprintf("Public original /%d", i+1)
			}
			if p.Text != want {
				t.Errorf("rank %d passage = %q, want %q", i+1, p.Text, want)
			}
		}
	})
}

func TestPassageReadsShareQueryBudgetWithSearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		defer func() {
			close(release)
			synctest.Wait()
		}()
		x := passageFixture([]string{"a.example", "b.example", "b.example", "c.example"}, 5*time.Second,
			func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				if r.URL.Path == "/2" {
					// A custom transport can fail to observe cancellation in time.
					<-release
				}
				return researchResponse(r, "text/plain", "Public original "+r.URL.Path), nil
			})
		start := time.Now()
		got := x.retrievePublic(t.Context(), publicQuery{id: "researcher-1", terms: "public design"})
		if elapsed := time.Since(start); elapsed != publicQueryTimeout {
			t.Fatalf("query took %s, want %s", elapsed, publicQueryTimeout)
		}
		if calls.Load() != 2 || len(got.sources) != 4 || got.passages[0].Text == "" || got.passages[1].Text != "" || got.passages[2].Text != "" || got.passages[3].Text != "" {
			t.Fatalf("expected all four leads, one timely passage and two calls, got %+v (%d calls)", got, calls.Load())
		}
		if len(got.search.Issues) != 2 || !strings.Contains(got.search.Issues[0], "time budget") || !strings.Contains(got.search.Issues[1], "Rank 2: context deadline exceeded") {
			t.Fatalf("expected budget and source deadline issues, got %v", got.search.Issues)
		}
	})
}

func TestPassageReadCallerCancellationLeavesQueryResumable(t *testing.T) {
	store := record.Store{Dir: t.TempDir()}
	brief := research.Brief{ID: "canceled-read", Question: "Find the public design."}
	saveBriefFixture(t, store, brief)

	entered := make(chan struct{})
	blocked := true
	var calls atomic.Int32
	x := passageFixture([]string{"a.example"}, 0, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if blocked {
			close(entered)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return researchResponse(r, "text/plain", "Public original."), nil
	})
	x.plan.ResearchID = brief.ID
	queries := []publicQuery{{id: "researcher-1", terms: "public design"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-entered
		cancel()
	}()
	if _, err := x.brokerPackets(ctx, store, queries); !errors.Is(err, context.Canceled) {
		t.Fatalf("query cancellation = %v, want context.Canceled", err)
	}
	if got := readBriefFixture(t, store, brief.ID); len(got.Searches)+len(got.Sources)+len(got.Notes) != 0 {
		t.Fatalf("canceled query updated the saved brief: %+v", got)
	}
	blocked = false
	packets, err := x.brokerPackets(t.Context(), store, queries)
	if err != nil || len(packets) != 1 || !slices.Equal(packets[0].passages, []int{1}) || calls.Load() != 2 {
		t.Fatalf("retry did not save the ranked passage: %+v, %v (%d calls)", packets, err, calls.Load())
	}
	resumed, err := x.brokerPackets(t.Context(), store, queries)
	if err != nil || len(resumed) != 1 || resumed[0].text != packets[0].text || calls.Load() != 2 {
		t.Fatalf("resume did not reuse the saved packet: %+v, %v (%d calls)", resumed, err, calls.Load())
	}
}

func TestResearchTeamPreservesLiteralIETFTitleAndDistinctScopes(t *testing.T) {
	store, opts := workflowFixture(t)
	const title = "Transmission Control Protocol"
	const primary = "An endpoint establishes a TCP connection using the three-way handshake."
	brief := research.Brief{ID: "ietf-title", Question: "How should the implementation use the protocol?",
		SearchTemplate: &research.Search{Query: title, Providers: []string{"ietf"}, Limit: 6}}
	saveBriefFixture(t, store, brief)
	plan := workflowPlan(t, core.Request{Shape: ".x2", Workflow: "research", Task: brief.Question, ResearchID: brief.ID})

	var mu sync.Mutex
	var queries, started []string
	var opened int
	opts.ResearchBroker = &research.Broker{SearchEnabled: true, ReadEnabled: true, Client: &http.Client{
		Transport: researchTransport(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			if r.URL.Host != "datatracker.ietf.org" {
				return nil, fmt.Errorf("unexpected IETF fixture host %q", r.URL.Host)
			}
			switch r.URL.Path {
			case "/api/v1/doc/document/":
				terms := r.URL.Query().Get("title__icontains")
				queries = append(queries, terms)
				if strings.Contains(strings.ToLower(title), strings.ToLower(terms)) {
					doc := fmt.Sprintf(`{"objects":[{"name":"rfc9293","title":%q,"time":"2022-08-01"}]}`, title)
					return researchResponse(r, "application/json", doc), nil
				}
				return researchResponse(r, "application/json", `{"objects":[]}`), nil
			case "/doc/rfc9293/":
				opened++
				return researchResponse(r, "text/plain; charset=utf-8", primary), nil
			default:
				return nil, fmt.Errorf("unexpected IETF fixture URL %s", r.URL)
			}
		}),
	}}
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		req.OnStart()
		if !req.ReadOnly {
			t.Error("team member received a writable session")
		}
		switch {
		case strings.Contains(req.Prompt, "researcher-1 (researcher)"):
			started = append(started, "researcher-1")
			for _, expected := range []string{"Investigate the primary source and its baseline claims.", "Public query: " + title + "\n", primary} {
				if !strings.Contains(req.Prompt, expected) {
					t.Errorf("primary researcher did not receive %q", expected)
				}
			}
			_, err := io.WriteString(out, `{"notes":[{"kind":"finding","text":"TCP connections use a three-way handshake.","cites":[1]}]}`)
			return err
		case strings.Contains(req.Prompt, "researcher-2 (researcher)"):
			started = append(started, "researcher-2")
			for _, expected := range []string{"Investigate implementation details.", "Public query: " + title + " implementation details\n"} {
				if !strings.Contains(req.Prompt, expected) {
					t.Errorf("second researcher did not receive %q", expected)
				}
			}
			_, err := io.WriteString(out, `{"notes":[{"kind":"gap","text":"The implementation query returned no separate standard."}]}`)
			return err
		default:
			started = append(started, "root")
			if !strings.Contains(req.Prompt, primary) || !strings.Contains(req.Prompt, "TCP connections use a three-way handshake.") {
				t.Error("lead missed the IETF passage or the worker finding")
			}
			_, err := io.WriteString(out, `{"notes":[{"kind":"finding","text":"Implement the documented three-way handshake.","cites":[1]}]}`)
			return err
		}
	}
	run := record.Run{ID: "literal-ietf", Host: opts.Host}
	if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
		t.Fatal(err)
	}
	got := readBriefFixture(t, store, brief.ID)
	slices.Sort(queries)
	slices.Sort(started)
	if !slices.Equal(queries, []string{title, title + " implementation details"}) || opened != 1 ||
		!slices.Equal(started, []string{"researcher-1", "researcher-2", "root"}) || run.Calls != 3 ||
		len(got.Synthesis) != 1 || !slices.Equal(got.Synthesis[0].Cites, []int{1}) {
		t.Fatalf("queries=%q opened=%d sessions=%q starts=%d synthesis=%+v", queries, opened, started, run.Calls, got.Synthesis)
	}
}

func TestResearchTeamOpensRankFourAfterThreeAccessWalls(t *testing.T) {
	for _, tc := range []struct {
		name         string
		blocked      int
		wantAttempts int
		firstPassage int
	}{
		{name: "fall back through blocked leads", blocked: 3, wantAttempts: 6, firstPassage: 4},
		{name: "stop after three successful opens", wantAttempts: 3, firstPassage: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, opts := workflowFixture(t)
			brief := research.Brief{ID: "ranked-results", Question: "Find the accessible design.",
				SearchTemplate: &research.Search{Query: "public design", Providers: []string{"github"}, Limit: 6}}
			if tc.blocked > 0 {
				// A previous broker could save a clamped shortlist without recording the actual limit.
				brief.Searches = append(brief.Searches, research.Search{Query: "public design", Origin: "broker-fallback/researcher-1"})
			}
			saveBriefFixture(t, store, brief)
			plan := workflowPlan(t, core.Request{Shape: ".x1", Workflow: "research", Task: brief.Question, ResearchID: brief.ID})

			var attempted []string
			opts.ResearchBroker = &research.Broker{SearchEnabled: true, ReadEnabled: true, Client: &http.Client{
				Transport: researchTransport(func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host {
					case "api.github.com":
						var items []string
						for i := 1; i <= 7; i++ {
							items = append(items, fmt.Sprintf(`{"full_name":"Rank %d","html_url":"https://originals.example/%d"}`, i, i))
						}
						return researchResponse(r, "application/json", `{"items":[`+strings.Join(items, ",")+`]}`), nil
					case "originals.example":
						attempted = append(attempted, r.URL.Path)
						for i := 1; i <= tc.blocked; i++ {
							if r.URL.Path == fmt.Sprint("/", i) {
								resp := researchResponse(r, "text/plain", "Access denied")
								resp.StatusCode = http.StatusForbidden
								return resp, nil
							}
						}
						return researchResponse(r, "text/plain", "Public original "+r.URL.Path+" defines an observable interface with a documented constraint."), nil
					default:
						return nil, fmt.Errorf("unexpected fallback fixture URL %s", r.URL)
					}
				}),
			}}
			started := 0
			call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
				req.OnStart()
				started++
				if !req.ReadOnly || !strings.Contains(req.Prompt, fmt.Sprintf("Public original /%d defines", tc.firstPassage)) {
					t.Errorf("expected a read-only prompt with the passage at rank %d", tc.firstPassage)
				}
				for i := 1; i <= tc.blocked; i++ {
					if !strings.Contains(req.Prompt, fmt.Sprintf("Evidence gap: Could not open Rank %d:", i)) {
						t.Errorf("prompt missed the access gap at rank %d", i)
					}
				}
				_, err := fmt.Fprintf(out, `{"notes":[{"kind":"finding","text":"An opened original documents the interface.","cites":[%d]}]}`, tc.firstPassage)
				return err
			}
			run := record.Run{ID: "broker-fallback", Host: opts.Host}
			if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
				t.Fatal(err)
			}
			got := readBriefFixture(t, store, brief.ID)
			wantSearches := len(brief.Searches) + 1
			if len(got.Searches) != wantSearches {
				t.Fatalf("expected %d saved searches, got %+v", wantSearches, got.Searches)
			}
			search := got.Searches[len(got.Searches)-1]
			if len(attempted) != tc.wantAttempts || started != 2 || run.Calls != started ||
				search.Limit != 6 || len(search.SourceIDs) != 6 || len(search.Issues) != tc.blocked {
				t.Fatalf("attempted=%q started=%d starts=%d searches=%+v", attempted, started, run.Calls, got.Searches)
			}
			for i := 1; i <= tc.blocked; i++ {
				if !strings.Contains(search.Issues[i-1], fmt.Sprintf("Rank %d:", i)) {
					t.Errorf("brief missed the access gap at rank %d", i)
				}
			}
		})
	}
}

func TestResearchTeamCanCiteOldOpenedCopyShownInSavedHandoff(t *testing.T) {
	store, opts := workflowFixture(t)
	const opened = "https://open.example/chapter"
	const locator = "Section 4.1"
	const decision = "The lead selected the fixed-size queue."
	brief := research.Brief{ID: "saved-open", Question: "Review the public source behind the queue decision.",
		Sources:   []research.Source{{Title: "Queue study", URL: "https://index.example/work"}},
		Synthesis: []research.Note{{Kind: "decision", Text: decision, Cites: []int{1}}},
	}
	if err := brief.AddPassage(1, research.Passage{
		URL: opened, Location: locator, Text: "The fixed-size queue has a stated bound on memory use.", Kind: "text",
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 9 {
		brief.Notes = append(brief.Notes, research.Note{Kind: "context", Text: fmt.Sprintf("Recent recorded context %d", i)})
	}
	saveBriefFixture(t, store, brief)
	plan := workflowPlan(t, core.Request{Shape: ".x1", Workflow: "research", Task: brief.Question, ResearchID: brief.ID})
	opts.ResearchBroker = &research.Broker{}
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		req.OnStart()
		for _, expected := range []string{decision, opened, locator, "[S1] Queue study"} {
			if !strings.Contains(req.Prompt, expected) {
				t.Errorf("saved handoff missed %q", expected)
			}
		}
		_, err := io.WriteString(out, `{"notes":[{"kind":"finding","text":"The old opened source states the queue bound.","cites":[1]}]}`)
		return err
	}
	run := record.Run{ID: "proof-handoff", Host: opts.Host}
	if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
		t.Fatal(err)
	}
	if run.Calls != 2 {
		t.Fatalf("expected two launches, got %d", run.Calls)
	}
}

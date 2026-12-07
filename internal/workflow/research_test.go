package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

type researchTransport func(*http.Request) (*http.Response, error)

func (f researchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func researchResponse(req *http.Request, media, body string) *http.Response {
	return &http.Response{
		StatusCode: 200, Header: http.Header{"Content-Type": {media}},
		Body: io.NopCloser(strings.NewReader(body)), Request: req,
	}
}

func saveBriefFixture(t *testing.T, store record.Store, b research.Brief) {
	t.Helper()
	if err := store.Update(func(st *record.State) error {
		st.Research = []research.Brief{b}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func readBriefFixture(t *testing.T, store record.Store, id string) *research.Brief {
	t.Helper()
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.ResearchBrief(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBrokeredResearchSynthesisAcrossHosts(t *testing.T) {
	_, opts := workflowFixture(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, info := range host.List() {
		name := info.Binary
		if os.PathSeparator == '\\' {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		"cursor-agent": "", "node": "", "node.exe": "", "index.js": "",
		"package.json": `{"name":"@anysphere/agent-cli-runtime"}`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, info := range host.List() {
		t.Run(info.Name, func(t *testing.T) {
			const private = "SECRET_WORKSPACE_TERM"
			const query = "incremental parsing"
			brief := research.Brief{ID: "fixture", Question: "Which parser fits " + private + "?",
				SearchTemplate: &research.Search{Query: query, Providers: []string{"github"}}}
			for id := range 7 {
				brief.Sources = append(brief.Sources, research.Source{
					Title: fmt.Sprintf("Saved source %d", id+1), URL: fmt.Sprintf("https://saved.example/%d", id+1),
				})
			}
			brief.Searches = append(brief.Searches, research.Search{Query: "previous follow-up terms", SourceIDs: []int{7}})
			store := record.Store{Dir: t.TempDir()}
			saveBriefFixture(t, store, brief)
			plan := workflowPlan(t, core.Request{Shape: ".x2", Workflow: "research", Task: brief.Question, ResearchID: brief.ID})
			opts := opts
			opts.Host = info.Name
			var mu sync.Mutex
			var called, searched, opened []string
			opts.ResearchBroker = &research.Broker{SearchEnabled: true, ReadEnabled: true, Client: &http.Client{
				Transport: researchTransport(func(r *http.Request) (*http.Response, error) {
					mu.Lock()
					defer mu.Unlock()
					if r.URL.Host == "api.github.com" {
						terms := r.URL.Query().Get("q")
						searched = append(searched, terms)
						if strings.Contains(terms, private) || !strings.HasPrefix(terms, query) {
							t.Errorf("unexpected provider terms %q", terms)
						}
						var name string
						switch {
						case strings.TrimSuffix(terms, " is:public") == query:
							name = "comparison"
						case strings.Contains(terms, "implementation details"):
							name = "implementation"
						case strings.Contains(terms, "additional sources for hardware latency"):
							name = "latency"
						default:
							return nil, fmt.Errorf("unexpected search %q", terms)
						}
						body := fmt.Sprintf(`{"items":[{"full_name":%q,"html_url":%q}]}`, name, "https://papers.example/"+name)
						return researchResponse(r, "application/json", body), nil
					}
					opened = append(opened, r.URL.Path)
					doc := map[string]string{
						"/comparison":     "Paper comparison contains VERBATIM_COMPARISON and hardware latency as an unresolved limitation.",
						"/implementation": "The public implementation contains VERBATIM_IMPLEMENTATION and provides reproducible data.",
						"/latency":        "The follow-up study contains VERBATIM_FOLLOW_UP and measures parser latency at the hardware boundary.",
					}[r.URL.Path]
					if doc == "" {
						return nil, fmt.Errorf("unexpected source %s", r.URL)
					}
					return researchResponse(r, "text/plain; charset=utf-8", doc), nil
				}),
			}}
			call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
				mu.Lock()
				defer mu.Unlock()
				if !req.ReadOnly || req.Host != info.Name || !strings.Contains(req.Prompt, private) {
					t.Errorf("unexpected host request: %+v", req)
				}
				switch {
				case strings.Contains(req.Prompt, "researcher-1 (researcher)"):
					called = append(called, "researcher-1")
					if !strings.Contains(req.Prompt, "[S7] Saved source 7") || !strings.Contains(req.Prompt, "previous follow-up terms") {
						t.Error("first worker missed the previously saved follow-up entry and its query")
					}
					if !strings.Contains(req.Prompt, "VERBATIM_COMPARISON") || strings.Contains(req.Prompt, "VERBATIM_IMPLEMENTATION") {
						t.Error("first worker missed its own new passage or received the other worker's")
					}
					fmt.Fprint(out, `{"notes":[{"kind":"finding","text":"The comparison leaves a measurement gap.","cites":[8]}],"follow_up":"hardware latency"}`)
				case strings.Contains(req.Prompt, "researcher-2 (researcher)"):
					called = append(called, "researcher-2")
					if !strings.Contains(req.Prompt, "VERBATIM_IMPLEMENTATION") || strings.Contains(req.Prompt, "VERBATIM_COMPARISON") {
						t.Error("second worker missed its own new passage or received the other worker's")
					}
					fmt.Fprint(out, `{"notes":[{"kind":"finding","text":"The implementation provides reproducible data.","cites":[9]}]}`)
				default:
					called = append(called, "lead")
					for _, expected := range []string{"VERBATIM_FOLLOW_UP", "measurement gap", "reproducible data", "[S10]"} {
						if !strings.Contains(req.Prompt, expected) {
							t.Errorf("lead did not receive %q", expected)
						}
					}
					if len(called) != 3 {
						t.Error("lead launched before its researchers")
					}
					fmt.Fprint(out, `{"notes":[{"kind":"finding","text":"The follow-up measures latency.","cites":[10]}]}`)
				}
				req.OnStart()
				return nil
			}
			run := record.Run{ID: "group", Host: opts.Host}
			if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
				t.Fatal(err)
			}
			got := readBriefFixture(t, store, brief.ID)
			slices.Sort(called)
			if !slices.Equal(called, []string{"lead", "researcher-1", "researcher-2"}) || run.Calls != 3 ||
				len(searched) != 3 || len(opened) != 3 || len(got.Searches) != 4 || len(got.Synthesis) != 1 ||
				!slices.Equal(got.Synthesis[0].Cites, []int{10}) || run.Patch != "" {
				t.Fatalf("bad group receipt: calls %v, queries %v, opened %v, synthesis %v, receipt %+v", called, searched, opened, got.Synthesis, run)
			}
		})
	}
}

func TestBrokeredResearchClarifiesBeforeNetworkOrWorkers(t *testing.T) {
	store, opts := workflowFixture(t)
	brief := research.Brief{ID: "clarification", Question: "Research this."}
	saveBriefFixture(t, store, brief)
	plan := workflowPlan(t, core.Request{Shape: ".x2", Workflow: "research", Task: brief.Question, ResearchID: brief.ID})
	opts.ResearchBroker = &research.Broker{SearchEnabled: true, ReadEnabled: true, Client: &http.Client{
		Transport: researchTransport(func(*http.Request) (*http.Response, error) {
			t.Error("provider called before clarification")
			return nil, errors.New("unexpected provider call")
		}),
	}}
	const question = "Which aspect of the system should the brief investigate?"
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		if !req.ReadOnly || !strings.Contains(req.Prompt, "root (orchestrator)") {
			t.Errorf("unexpected clarification host request: %+v", req)
		}
		_, err := fmt.Fprintf(out, `{"clarification":%q}`, question)
		return err
	}
	run := record.Run{ID: "clarify", Host: opts.Host}
	if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
		t.Fatal(err)
	}
	got := readBriefFixture(t, store, brief.ID)
	if got.Clarification != question || len(got.Sources) != 0 || len(got.Searches) != 0 ||
		len(got.Synthesis) != 0 || run.Calls != 1 {
		t.Fatalf("clarification = %+v, calls = %d", got, run.Calls)
	}
}

func TestResearchCitationBoundToDeliveredRowsBeforeCheckpoint(t *testing.T) {
	store, opts := workflowFixture(t)
	brief := research.Brief{ID: "citation-fixture", Question: "Why does [S1] differ from [S8]?"}
	for i := 1; i <= 7; i++ {
		brief.Sources = append(brief.Sources, research.Source{Title: fmt.Sprintf("entry %d", i), URL: fmt.Sprintf("https://source.example/%d", i)})
	}
	saveBriefFixture(t, store, brief)
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "RESEARCH", Task: brief.Question, ResearchID: brief.ID})
	// Follow-up search holds the last six delivered rows constant across the concurrent append.
	brief.Searches = []research.Search{{Query: "tested", SourceIDs: []int{2, 3, 4, 5, 6, 7}}}
	saveBriefFixture(t, store, brief)
	run := record.Run{ID: "citations", Host: opts.Host}
	seen := 0
	invokeFor := func(id int, appendWhileRunning bool) invoke {
		return func(ctx context.Context, req host.Request, out, _ io.Writer) error {
			seen++
			if !strings.Contains(req.Prompt, "[S1] differ from [S8]") || strings.Contains(req.Prompt, "[S1] entry") ||
				strings.Contains(req.Prompt, "[S8] entry") {
				t.Error("unexpected evidence rows in worker prompt")
			}
			if appendWhileRunning {
				if err := store.UpdateContext(ctx, func(st *record.State) error {
					b, err := st.ResearchBrief(brief.ID)
					if err != nil {
						return err
					}
					b.Sources = append(b.Sources, research.Source{Title: "entry 8", URL: "https://source.example/8"})
					return nil
				}); err != nil {
					return err
				}
			}
			_, err := fmt.Fprintf(out, `{"notes":[{"kind":"finding","text":"A cited result." ,"cites":[%d]}]}`, id)
			return err
		}
	}
	for _, id := range []int{1, 8} {
		err := execute(t.Context(), plan, store, &run, opts, invokeFor(id, id == 8))
		if err == nil || !strings.Contains(err.Error(), "unknown or undisclosed research source") {
			t.Fatalf("S%d incorrectly accepted: %v", id, err)
		}
	}
	if err := execute(t.Context(), plan, store, &run, opts, invokeFor(6, false)); err != nil {
		t.Fatal(err)
	}
	got := readBriefFixture(t, store, brief.ID)
	if seen != 3 || len(got.Notes) != 1 || !slices.Equal(got.Notes[0].Cites, []int{6}) {
		t.Fatalf("attempts %d, notes %+v", seen, got.Notes)
	}
}

func TestFollowUpTermsAreBoundToPublicEvidence(t *testing.T) {
	packet := evidencePacket{public: []string{"The hardware latency, with paired trials, is unclear."}}
	for _, tc := range []struct {
		phrase string
		ok     bool
	}{
		{"hardware latency", true}, {"latency", true}, {"paired trials", true},
		{"hardware", true}, {"hard", false}, {"cirrus staging account", false},
		{"incremental parser", true}, {"limitations", true}, {"latency, with", false},
	} {
		if got := publicFollowUp(tc.phrase, "incremental parser", packet); got != tc.ok {
			t.Errorf("follow-up %q accepted = %t; want %t", tc.phrase, got, tc.ok)
		}
	}
}

func TestResearchWorkflowSpellingPersistsSameNotes(t *testing.T) {
	store, opts := workflowFixture(t)
	for i, spelling := range []string{"research", "RESEARCH"} {
		brief := research.Brief{ID: spelling, Question: "How is this supported?", Sources: []research.Source{
			{Title: "Study", URL: "https://paper.example/article"},
		}}
		saveBriefFixture(t, store, brief)
		plan := workflowPlan(t, core.Request{Shape: "_", Workflow: spelling, Task: brief.Question, ResearchID: brief.ID})
		run := record.Run{ID: fmt.Sprintf("term-%d", i), Host: opts.Host}
		invoke := func(_ context.Context, _ host.Request, out, _ io.Writer) error {
			_, err := io.WriteString(out, `{"notes":[{"kind":"finding","text":"Published data.","cites":[1]}]}`)
			return err
		}
		if err := execute(t.Context(), plan, store, &run, opts, invoke); err != nil {
			t.Fatal(err)
		}
		got := readBriefFixture(t, store, brief.ID)
		if len(got.Notes) != 1 || got.Notes[0].Text != "Published data." || !slices.Equal(got.Notes[0].Cites, []int{1}) {
			t.Fatalf("%q saved different notes: %+v", spelling, got.Notes)
		}
	}
}

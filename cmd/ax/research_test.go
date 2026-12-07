package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
	"agenttricks/internal/settings"
)

func TestResearchHandoffAcrossProjectsAndHosts(t *testing.T) {
	project := t.TempDir()
	isolate(t)
	t.Setenv("AX_STATE_DIR", t.TempDir())
	store, err := record.Open(project)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Update(func(st *record.State) error {
		b := research.Brief{ID: "brief1", Question: "Latency < 16 ms?"}
		var initial []research.Source
		for i := range 6 {
			initial = append(initial, research.Source{Title: "An original paper", URL: fmt.Sprintf("https://example.org/abs/%d", i+1), Date: "2026-11-10"})
		}
		b.Append(research.Search{Query: "initial", Providers: []string{"arxiv"}}, initial)
		b.Append(research.Search{Query: "follow up original implementation", Providers: []string{"github"}}, []research.Source{
			{Title: "Uncited implementation", URL: "https://github.com/example/source", Date: "2026-11-17"},
		})
		st.Research = append(st.Research, b)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	call := func(dir string, args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		cmd := append([]string{args[0], "--project", dir}, args[1:]...)
		err := runCLI(t.Context(), cmd, &out, &out)
		return out.String(), err
	}
	note := "§3 measured the edit path."
	if _, err = call(project, "research", "note", "latest", "--cite", "1", "--", note); err != nil {
		t.Fatal(err)
	}
	for _, h := range host.List() {
		raw, err := call(project, "expand", ".x2", "research", "--host", h.Name, "--research", "brief1", "--json", "--", "Choose a parser")
		if err != nil {
			t.Fatal(h.Name, err)
		}
		var p core.Plan
		if err = json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if p.Task != "Choose a parser" || p.ResearchID != "brief1" || len(p.Nodes) != 2 {
			t.Fatal(p)
		}
		for _, n := range p.Nodes {
			prompt, err := core.WorkerPrompt(p, n.ID)
			if err != nil || !n.Fresh || n.Role != "researcher" || !strings.Contains(prompt, note) || !strings.Contains(prompt, "one focused clarification") ||
				!strings.Contains(prompt, "[S7] Uncited implementation") || !strings.Contains(prompt, "Search query: follow up original implementation") {
				t.Fatal(n, prompt, err)
			}
		}
	}
	if raw, err := call(project, "research", "show", "latest", "--format", "latex"); err != nil || !strings.Contains(raw, `\cite{s1}`) {
		t.Fatal(raw, err)
	}
	if _, err := call(t.TempDir(), "research", "show", "brief1"); err == nil {
		t.Fatal("cross-project research leaked")
	}
	if _, err := call(project, "disable", "research.search"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"research", "new topic"}, {"research", "--", "new topic"}, {"research", "search", "--", "new topic"}} {
		if _, err := call(project, args...); err == nil || !strings.Contains(said(err), "disabled") {
			t.Fatal(args, err)
		}
	}
}

func TestResearchTeamRejectsInvalidEffortBeforeAnyWork(t *testing.T) {
	a, store := researchFixture(t)
	var err error
	a.o, err = parse([]string{"search", "--agents", "2", "--source", "arxiv", "--effort", "researcher=typo", "--", "Measure an incremental parser"})
	if err != nil {
		t.Fatal(err)
	}
	err = a.researchWithClient(t.Context(), func() *http.Client {
		t.Fatal("invalid team options reached the public HTTP client")
		return nil
	})
	if err == nil || !strings.Contains(strings.ToLower(said(err)), "effort") {
		t.Fatalf("expected invalid effort rejection, got %v", err)
	}
	state, err := store.Read()
	if err != nil || len(state.Research) != 0 || len(state.Runs) != 0 {
		t.Fatalf("invalid options persisted research or run state: %#v %v", state, err)
	}
}

func TestResearchReadIsOnlyManualCommandThatSavesPassages(t *testing.T) {
	a, store := researchFixture(t)
	if err := store.Update(func(st *record.State) error {
		st.Research = append(st.Research, research.Brief{ID: "fixture", Sources: []research.Source{{URL: "https://example.org/original"}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var err error
	a.o, err = parse([]string{"note", "fixture", "--kind", "passage", "--", "manually entered text"})
	if err != nil {
		t.Fatal(err)
	}
	client := func() *http.Client {
		return &http.Client{Transport: researchFixtureTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://example.org/original" {
				t.Fatalf("unexpected fetch: %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain; charset=windows-1252"}},
				Body: io.NopCloser(strings.NewReader("The evidence discusses caf\xe9 measurement.")), Request: r}, nil
		})}
	}
	if err := a.researchWithClient(t.Context(), client); err == nil || !strings.Contains(said(err), "--kind") {
		t.Fatalf("manual passage was not rejected: %v", err)
	}
	a.o, err = parse([]string{"read", "fixture", "1", "--match", "café"})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.researchWithClient(t.Context(), client); err != nil {
		t.Fatal(err)
	}
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := state.ResearchBrief("fixture")
	if err != nil || len(saved.Notes) != 1 {
		t.Fatalf("expected one retrieved note, got %#v %v", saved, err)
	}
	n := saved.Notes[0]
	if n.Passage == nil || len(n.Cites) != 1 || n.Cites[0] != 1 || !strings.Contains(n.Passage.Text, "café") {
		t.Fatalf("retrieved note has incomplete provenance: %#v", n)
	}
}

func researchFixture(t *testing.T) (app, record.Store) {
	t.Helper()
	dir := t.TempDir()
	isolate(t)
	t.Setenv("AX_STATE_DIR", t.TempDir())
	cfg, err := settings.LoadFor(dir, "", "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	store, err := record.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return app{dir: dir, cfg: cfg, out: io.Discard, log: io.Discard}, store
}

type researchFixtureTransport func(*http.Request) (*http.Response, error)

func (f researchFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

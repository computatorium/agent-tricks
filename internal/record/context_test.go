package record

import (
	"context"
	"strings"
	"sync"
	"testing"

	"agenttricks/internal/catalog"
)

func TestConcurrentModelArchiveIsIdempotent(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	const previous, observed, current = "sonnet-old", "claude-sonnet-old-stable", "sonnet"
	if err := store.Update(func(st *State) error {
		st.Contexts = []Context{{Run: "old", Session: "root", Host: "claude", Role: "builder", Model: observed, Selection: previous}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	filter := ContextFilter{Host: "claude", NewModels: map[string]string{"builder": current}}
	ready, proceed := make(chan struct{}, 2), make(chan struct{})
	var wg sync.WaitGroup
	var results [2]string
	var failures [2]error
	for i := range results {
		wg.Go(func() {
			st, err := store.Read()
			if err != nil || len(st.Contexts) != 1 || !filter.Matches(st.Contexts[0]) {
				t.Errorf("pre-archive snapshot: %+v, %v", st, err)
			}
			ready <- struct{}{}
			<-proceed
			failures[i] = store.UpdateContext(context.Background(), func(st *State) error {
				var err error
				results[i], err = st.ArchiveChangedModels(filter)
				return err
			})
		})
	}
	<-ready
	<-ready
	close(proceed)
	wg.Wait()
	st, err := store.Read()
	if err != nil || failures[0] != nil || failures[1] != nil || (results[0] == "") == (results[1] == "") ||
		len(st.Contexts) != 0 || len(st.Archives) != 1 {
		t.Fatalf("concurrent outcomes %q and %v, state %+v, err %v", results, failures, st, err)
	}
}

func TestStableReportedModelKeepsContextsActive(t *testing.T) {
	binding := Binding{Selection: catalog.Selection{ID: "sonnet"}, SentModel: "sonnet", ReportedModel: "claude-sonnet-5-5"}
	r := Run{ID: "completed", Host: "claude", ModelsUsed: map[string]Binding{"root": binding}}
	st := State{
		Runs: []Run{r}, Contexts: NewContext(r, "root", "builder", "anthropic", binding.ReportedModel, "evidence", binding),
	}
	// Legacy contexts omit the selection even though the saved run has its precise binding.
	st.Contexts[0].Selection = ""
	for range 2 {
		snapshot, err := st.ArchiveChangedModels(ContextFilter{Host: "claude", NewModels: map[string]string{"builder": "sonnet"}})
		if err != nil || snapshot != "" || len(st.Contexts) != 2 || len(st.Archives) != 0 {
			t.Fatalf("stable binding archived history: %q, %+v, %v", snapshot, st, err)
		}
	}
}

func TestRestoreOverlappingSummariesPreservesTranscript(t *testing.T) {
	original := Context{Run: "run", Session: "root", Kind: "transcript", Text: strings.Repeat("word ", 64) + "last", File: "artifacts/full.txt"}
	st := State{Contexts: []Context{original}}
	full, err := st.ArchiveContexts(ContextFilter{}, "summarize")
	if err != nil {
		t.Fatal(err)
	}
	summary, err := st.ArchiveContexts(ContextFilter{}, "archive")
	if err != nil {
		t.Fatal(err)
	}
	for _, snap := range []string{full, summary} {
		if err := st.Restore(snap); err != nil {
			t.Fatal(err)
		}
	}
	if len(st.Contexts) != 1 || st.Contexts[0] != original || len(st.Archives) != 0 {
		t.Fatalf("restoration lost the full transcript: %+v", st)
	}
	st.Archives = append(st.Archives, Snapshot{ID: "conflict", Contexts: []Context{
		{Run: original.Run, Session: original.Session, Kind: original.Kind, Text: "different transcript"},
	}})
	if err := st.Restore("conflict"); err == nil || len(st.Archives) != 1 || len(st.Contexts) != 1 || st.Contexts[0] != original {
		t.Fatalf("a conflict replaced data or consumed the archive: %+v, %v", st, err)
	}
}

package record

import (
	"agenttricks/internal/failure"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestStoreRecordsItsProject(t *testing.T) {
	project := t.TempDir()
	store, err := Open(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(t.Context(), Run{ID: "r1"}); err != nil {
		t.Fatal(err)
	}
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	if st.Project != want || store.Project != want {
		t.Errorf("project = %q, store %q; want %q", st.Project, store.Project, want)
	}
	bare := Store{Dir: t.TempDir()}
	if err := bare.Save(t.Context(), Run{ID: "r2"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := bare.Read(); st.Project != "" {
		t.Errorf("a store without a project stamped %q", st.Project)
	}
}

func TestConcurrentUpdates(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	const count = 12
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			if err := store.Save(t.Context(), Run{ID: fmt.Sprint(i)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Runs) != count {
		t.Errorf("got %d runs, want %d", len(st.Runs), count)
	}
}
func TestArchiveRoundTrip(t *testing.T) {
	st := State{Goal: Goal{Outcome: "keep"}, Runs: []Run{{ID: "a", Host: "pi"}, {ID: "b", Host: "agy"}}}
	id, err := st.Archive(Filter{Host: "pi"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Runs) != 1 || st.Runs[0].ID != "b" {
		t.Fatal(st.Runs)
	}
	if err = st.Restore(id); err != nil {
		t.Fatal(err)
	}
	if _, err = st.Find("a"); err != nil || st.Goal.Outcome != "keep" {
		t.Fatal(st, err)
	}
}

// A crash can leave a run marked running after its owner exits.
func TestArchiveForceClosesCrashedRun(t *testing.T) {
	st := State{Runs: []Run{{ID: "a", Status: "running"}}}
	if _, err := st.Archive(Filter{ID: "a"}); err == nil || !strings.Contains(strings.Join(failure.Lines(err), "\n"), "hint: --force") {
		t.Fatalf("active run archived or error unhelpful: %v", err)
	}
	if _, err := st.Archive(Filter{ID: "a", Force: true}); err != nil {
		t.Fatal(err)
	}
	if len(st.Runs) != 0 || st.Archives[0].Runs[0].Status != "interrupted" {
		t.Fatalf("%+v", st)
	}
}

func TestIDIsHexAndUnique(t *testing.T) {
	a, b := ID(), ID()
	if a == b || len(a) != 24 {
		t.Fatalf("%q %q", a, b)
	}
}

// Old completed runs drop their full plan; unfinished runs keep it.
func TestOldCompletedRunsLosePlans(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	plan := []byte(`{"profile":"p","task":"a long task"}`)
	err := store.Update(func(st *State) error {
		st.Runs = append(st.Runs, Run{ID: "stopped", Status: "stopped", Plan: plan})
		for i := range fullPlansKept + 3 {
			st.Runs = append(st.Runs, Run{ID: fmt.Sprint("done-", i), Status: "completed", Plan: plan})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if string(st.Runs[0].Plan) != string(plan) {
		t.Fatalf("unfinished run lost its plan: %s", st.Runs[0].Plan)
	}
	if got := string(st.Runs[1].Plan); got != `{"profile":"p"}` {
		t.Fatalf("oldest completed run plan %s", got)
	}
	if string(st.Runs[len(st.Runs)-1].Plan) != string(plan) {
		t.Fatal("newest completed run lost its plan")
	}
}

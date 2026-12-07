package main

import (
	"encoding/json"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/record"
)

func exportedRun(t *testing.T, call func(...string) (string, error)) string {
	t.Helper()
	p := core.Plan{Root: core.Assignment{Node: core.Node{ID: "root", Role: "orchestrator"}},
		Nodes: []core.Assignment{{Node: core.Node{ID: "builder-1", Role: "builder"}}, {Node: core.Node{ID: "reviewer-1", Role: "reviewer"}}}}
	var a app
	a.dir = "."
	id, err := a.saveExport(t.Context(), p, "codex")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestProgressTracksAnExportedPlan(t *testing.T) {
	call := testCLI(t)
	id := exportedRun(t, call)
	if out := commandOutput(t, call, "progress", id); !strings.Contains(out, "0 of 3 done") || !strings.Contains(out, "Left  root, builder-1, reviewer-1") {
		t.Fatalf("fresh export: %s", out)
	}
	commandOutput(t, call, "progress", id, "root", "done", "--session", "s-root")
	commandOutput(t, call, "progress", id, "builder-1", "running", "--session", "s-b1")
	out := commandOutput(t, call, "progress", id, "reviewer-1", "pending")
	for _, want := range []string{"1 of 3 done", "Left  builder-1, reviewer-1", "Continue  builder-1 in session s-b1"} {
		if !strings.Contains(out, want) {
			t.Errorf("progress lacks %q:\n%s", want, out)
		}
	}
	var view progressView
	if err := json.Unmarshal([]byte(commandOutput(t, call, "progress", "latest", "--json")), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Left) != 2 || len(view.Continue) != 1 || view.Continue[0].Session != "s-b1" || view.Status != record.StatusExported {
		t.Fatalf("json view: %+v", view)
	}
}

func TestProgressErrors(t *testing.T) {
	call := testCLI(t)
	id := exportedRun(t, call)
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"unknown state lists the valid ones", []string{"progress", id, "root", "finished"}, []string{"pending, running, done, failed, skipped"}},
		{"unknown assignment lists the valid ones", []string{"progress", id, "worker-9", "done"}, []string{"builder-1", "ax progress " + id}},
		{"unknown run points at history", []string{"progress", "nope"}, []string{"ax history list"}},
		{"resume of an exported plan is refused", []string{"resume", id}, []string{"exported", "ax progress " + id}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := call(tc.args...)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.want {
				if !strings.Contains(said(err), want) {
					t.Errorf("error %q lacks %q", said(err), want)
				}
			}
		})
	}
}

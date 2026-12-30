package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/record"
	"agenttricks/internal/settings"
)

func TestRetiredSearchDoesNotAffectProject(t *testing.T) {
	call := testCLI(t)
	path, err := settings.Path(".", true)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "[research]\nscrape = 'open'\n[feature]\nresearch = false\n")
	for _, argv := range [][]string{{"help", "--json"}, {"features"}, {"recipe"}, {"models", "matrix"}, {"config", "keys"}, {"prompt", "list"}, {"skill", "show"}} {
		if out := commandOutput(t, call, argv...); strings.Contains(strings.ToLower(out), "research") {
			t.Fatalf("obsolete feature in %v", argv)
		}
	}
	for _, argv := range [][]string{{"research", "list"}, {"plan", "--research", "latest"}, {"plan", ".x2", "research", "--", "task"}, {"help", "sources"}, {"config", "set", "research.scrape", "all"}} {
		if _, err := call(argv...); err == nil {
			t.Errorf("%v should fail", argv)
		}
	}
	commandOutput(t, call, "plan", ".x2", "review", "--", "review the parser")
	original := json.RawMessage(`[{"ID":"abc","Question":"saved"}]`)
	store := seedTestStore(t, record.State{Legacy: original, Runs: []record.Run{{ID: "old", Status: "stopped", Plan: json.RawMessage(`{"workflow":"review","research_id":"old"}`)}}})
	if _, err := call("resume", "old"); err == nil || !strings.Contains(said(err), "retired") {
		t.Fatalf("legacy run: %v", err)
	}
	commandOutput(t, call, "goal", "set", "Ship a fix")
	st, err := store.Read()
	if err != nil || string(st.Legacy) != string(original) {
		t.Fatalf("legacy data changed: %s, %v", st.Legacy, err)
	}
}

func TestRemoveIntegrationsKeepsLocalData(t *testing.T) {
	for _, args := range [][]string{{"skill", "remove"}, {"harness", "remove", "all"}, {"uninstall", "auto"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			call := testCLI(t)
			path := filepath.Join(os.Getenv("AX_STATE_DIR"), strings.Repeat("a", 32), "state.json")
			writeTestFile(t, path, "{}")
			commandOutput(t, call, args...)
			if !exists(path) {
				t.Errorf("%v deleted project state", args)
			}
		})
	}
}

func TestSuggestRoutesAgree(t *testing.T) {
	call := testCLI(t)
	if a, b := commandOutput(t, call, "help", "models", "suggest"), commandOutput(t, call, "help", "suggest"); a != b {
		t.Fatalf("different help: %s / %s", a, b)
	}
	commandOutput(t, call, "config", "set", "output.mode", "json")
	for _, args := range [][]string{{"suggest", "--", "test"}, {"models", "suggest", "--", "test"}} {
		if out := commandOutput(t, call, args...); !json.Valid([]byte(out)) {
			t.Fatalf("%v: %s", args, out)
		}
	}
	commandOutput(t, call, "disable", "models.suggest")
	if _, err := call("models", "suggest", "--", "test"); err == nil {
		t.Fatal("bypassed models.suggest switch")
	}
}

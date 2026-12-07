package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests never start a holder or touch power settings: only status, off
// with nothing held, and argument errors, all over a temporary state directory.
func TestAwakeStatusAndOffWithNothingHeld(t *testing.T) {
	call := testCLI(t)
	var state struct {
		Held    bool     `json:"held"`
		Pending []string `json:"pending"`
	}
	if err := json.Unmarshal([]byte(commandOutput(t, call, "awake", "status", "--json")), &state); err != nil || state.Held || len(state.Pending) != 0 {
		t.Errorf("status = %+v, %v", state, err)
	}
	if out := commandOutput(t, call, "awake", "off"); !strings.Contains(out, "keep-awake is off") {
		t.Errorf("off = %q", out)
	}
	if _, err := os.Stat(os.Getenv("AX_STATE_DIR") + "/awake"); err == nil {
		t.Error("off created state when nothing was held")
	}
}

func TestAwakeRejectsBadArguments(t *testing.T) {
	call := testCLI(t)
	for _, args := range [][]string{
		{"awake", "bogus"},
		{"awake", "on", "--for", "soon"},
		{"awake", "on", "--while", "abc"},
		{"awake", "on", "--inhibit", "nap"},
	} {
		if _, err := call(args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func resetJSON(t *testing.T, call func(...string) (string, error), args ...string) (clear, kept []map[string]any) {
	t.Helper()
	var plan struct {
		Clear []map[string]any `json:"clear"`
		Kept  []map[string]any `json:"kept"`
	}
	if err := json.Unmarshal([]byte(commandOutput(t, call, args...)), &plan); err != nil {
		t.Fatal(err)
	}
	return plan.Clear, plan.Kept
}

func hasPath(items []map[string]any, path string) bool {
	for _, item := range items {
		if item["path"] == path {
			return true
		}
	}
	return false
}

func TestResetPreviewKeepsCredentialBearingSettingsUnlessNamed(t *testing.T) {
	call := testCLI(t)
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	writeTestFile(t, filepath.Join(dir, "settings.json"), `{"apiKeyHelper":"x"}`)
	writeTestFile(t, filepath.Join(dir, "history.jsonl"), "p\n")
	settings := filepath.Join(dir, "settings.json")
	clear, kept := resetJSON(t, call, "reset", "claude", "--json")
	if hasPath(clear, settings) || !hasPath(kept, settings) || !hasPath(clear, filepath.Join(dir, "history.jsonl")) {
		t.Errorf("default preview: clear %v kept %v", clear, kept)
	}
	if clear, _ = resetJSON(t, call, "reset", "claude", "--what", "settings", "--json"); !hasPath(clear, settings) {
		t.Errorf("--what settings must select settings.json: %v", clear)
	}
}

func TestResetApplyAndUndoRoundTrip(t *testing.T) {
	call := testCLI(t)
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	history := filepath.Join(dir, "history.jsonl")
	writeTestFile(t, history, "prompt\n")
	// --force: the machine running the tests may well have a harness open.
	commandOutput(t, call, "reset", "claude", "--what", "history", "--apply", "--force")
	if _, err := os.Stat(history); err == nil {
		t.Fatal("history survived apply")
	}
	commandOutput(t, call, "reset", "undo", "--force")
	if got := readTestFile(t, history); got != "prompt\n" {
		t.Errorf("history after undo = %q", got)
	}
}

func TestResetNeedsAHarnessName(t *testing.T) {
	call := testCLI(t)
	t.Setenv("AX_HOST", "")
	if _, err := call("reset"); err == nil || !strings.Contains(said(err), "cannot tell which harness to reset: none was named") || !strings.Contains(said(err), "hint: ax reset all") {
		t.Errorf("error = %v", err)
	}
}

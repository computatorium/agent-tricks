package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/activity"
	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/settings"
)

func TestResetRejectsAmbiguousSelectionsBeforeApply(t *testing.T) {
	call := testCLI(t)
	history := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "history.jsonl")
	writeTestFile(t, history, "keep")
	for _, args := range [][]string{{"claude", "all"}, {"claude", "--what="}, {"claude", "--what", ", ,"}} {
		for _, apply := range []bool{false, true} {
			argv := append([]string{"reset"}, args...)
			if apply {
				argv = append(argv, "--apply")
			}
			if _, err := call(argv...); failure.Status(err) != failure.StatusMisused {
				t.Fatalf("%v: %v", argv, err)
			}
			data, err := os.ReadFile(history)
			if err != nil || string(data) != "keep" {
				t.Fatalf("%v changed history: %q, %v", argv, data, err)
			}
			entries, err := os.ReadDir(os.Getenv("AX_STATE_DIR"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("%v changed state: %+v, %v", argv, entries, err)
			}
		}
	}
}

func TestHookFeatureGateSkipsPresenceWrites(t *testing.T) {
	isolate(t)
	in, err := os.CreateTemp(t.TempDir(), "hook")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := in.WriteString(`{"session_id":"gate"}`); err != nil {
		t.Fatal(err)
	}
	stdin := os.Stdin
	os.Stdin = in
	t.Cleanup(func() { os.Stdin = stdin })
	path := activity.Path(hookStateDir(), "claude", "gate")
	for _, key := range []string{"hook", "hook.run", ""} {
		cfg := settings.Default()
		if key != "" {
			cfg.Features[key] = false
		}
		var out bytes.Buffer
		if _, err := in.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		handleHookEvent(t.Context(), &env{host: "claude", cfg: &cfg, out: &out}, options{words: []string{"run", "prompt"}})
		_, exists := activity.Load(path)
		if exists != (key == "") || out.Len() != 0 {
			t.Fatalf("%q: presence %t, out %q", key, exists, out.String())
		}
	}
}

func TestAcceptRunsInOriginalProjectWithQuotedTaskAndCostGuard(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("POSIX shell unavailable")
	}
	call := testCLI(t)
	dir := t.TempDir()
	task := "Review the parser's input"
	var preview core.Plan
	out := commandOutput(t, call, "plan", "--project", dir, "--host", "codex", "--profile", "daily", "--model", "sol@latest", "--max-cost", "12", "--input-tokens", "100", "--output-tokens", "50", "--json", "--", task)
	if err := json.Unmarshal([]byte(out), &preview); err != nil || preview.Recommended == nil {
		t.Fatalf("preview = %s, %v", out, err)
	}
	script := "set -- " + preview.Recommended.Accept + "\nprintf '%s\\0' \"$@\""
	raw, err := exec.Command(shell, "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	for flag, want := range map[string]string{"--project": dir, "--profile": "daily", "--max-cost": "12", "--input-tokens": "100", "--output-tokens": "50", "--model": "sol@latest", "--host": "codex"} {
		seen := false
		for i, arg := range args[:len(args)-1] {
			if arg == flag && args[i+1] == want {
				seen = true
			}
		}
		if !seen {
			t.Errorf("%s %s absent from %q", flag, want, args)
		}
	}
	t.Chdir(t.TempDir())
	dry := append([]string{args[1], "--dry-run"}, args[2:]...)
	var accepted core.Plan
	out = commandOutput(t, call, dry...)
	if err := json.Unmarshal([]byte(out), &accepted); err != nil || accepted.Task != task || accepted.Root.Model.ID != preview.Root.Model.ID {
		t.Fatalf("accepted plan: %v, %s", err, out)
	}
}

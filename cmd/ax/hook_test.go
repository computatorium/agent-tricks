package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func withStdin(t *testing.T, content string, keepOpen bool) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close(); w.Close() })
	if _, err := w.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if !keepOpen {
		w.Close()
	}
}

// R5: malformed input and unknown events must leave the harness running quietly.
func TestHookRunIsSilentAndSucceedsOnBadInput(t *testing.T) {
	call := testCLI(t)
	cases := []struct {
		name, stdin string
		args        []string
	}{
		{"garbage", "not json", []string{"hook", "run", "stop", "--host", "claude"}},
		{"empty", "", []string{"hook", "run", "stop"}},
		{"unknown event", "{}", []string{"hook", "run", "nonsense"}},
		{"no event", "{}", []string{"hook", "run"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withStdin(t, tc.stdin, false)
			out, err := call(tc.args...)
			if err != nil || out != "" {
				t.Fatalf("out %q err %v", out, err)
			}
		})
	}
}

// R5: a harness that never closes stdin cannot hold the hook past its budget.
func TestHookRunReturnsWithinBudgetWhenStdinHangs(t *testing.T) {
	call := testCLI(t)
	withStdin(t, `{"session_id":"s"`, true)
	start := time.Now()
	if _, err := call("hook", "run", "stop", "--host", "claude"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 50*time.Millisecond {
		t.Fatalf("hook took %v", took)
	}
}

func TestNotifyStatusJSONAndSendGate(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "notify", "status", "--json")
	if !strings.Contains(out, `"channel": "off"`) {
		t.Fatalf("status %s", out)
	}
	out = commandOutput(t, call, "notify", "send", "--event", "error", "--", "boom")
	if !strings.Contains(out, "not sent") {
		t.Fatalf("send with notifications off: %q", out)
	}
	if _, err := call("notify", "send", "--event", "nope", "--", "x"); err == nil || !strings.Contains(said(err), "agent-finished") {
		t.Fatalf("bad event error: %v", err)
	}
	if _, err := call("notify", "wat"); err == nil || !strings.Contains(said(err), "status, on, off, test, send") {
		t.Fatalf("bad action error: %v", err)
	}
}

// G-011: ax notify off must not report success while another section of the
// settings still switches notifications on.
func TestNotifyOffReportsAnOverridingSection(t *testing.T) {
	call := testCLI(t)
	path := filepath.Join(os.Getenv("AX_CONFIG_HOME"), "config.toml")
	writeTestFile(t, path, "[harness.codex.notify]\nchannel = 'both'\n")
	_, err := call("notify", "off")
	if err == nil || !strings.Contains(said(err), "still both") || !strings.Contains(said(err), path) {
		t.Fatalf("notify off with a harness section: %v", err)
	}
	writeTestFile(t, path, "")
	if out := commandOutput(t, call, "notify", "off"); !strings.Contains(out, "notify.channel = off") {
		t.Fatalf("notify off: %q", out)
	}
}

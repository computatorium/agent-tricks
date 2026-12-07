package main

import (
	"strings"
	"testing"
)

// A host's note sits on its own indented line under its row, so the table
// never grows wider than its two short columns.
func TestHookStatusPutsNotesUnderRows(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "hook", "status")
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if !strings.HasPrefix(lines[0], "host") || !strings.Contains(lines[0], "available") {
		t.Fatalf("header %q", lines[0])
	}
	notes := 0
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "  ") {
			notes++
		} else if len(line) > 120 {
			t.Errorf("row too wide (%d): %q", len(line), line)
		}
	}
	if notes == 0 {
		t.Fatalf("no indented note lines in %q", out)
	}
}

// R11: an explicit --channel must not turn on notifications the user switched off.
func TestNotifySendChannelDoesNotOverrideOff(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "notify", "send", "--channel", "out", "--event", "error", "--", "boom")
	if !strings.Contains(out, "not sent") {
		t.Fatalf("send with notify.channel=off and --channel out: %q", out)
	}
}

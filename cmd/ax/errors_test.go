package main

import (
	"agenttricks/internal/failure"
	"strings"
	"testing"
)

func TestMissingCommandErrorsNameTheRemedy(t *testing.T) {
	call := testCLI(t)
	for _, sub := range []string{"remove", "show", "run"} {
		_, err := call("command", sub, "missing")
		if err == nil || !strings.Contains(said(err), `the command "missing": no command is registered under that name`) || !strings.Contains(said(err), "hint: ax command list") {
			t.Errorf("command %s missing: %v", sub, err)
		}
	}
	if _, err := call("command", "show", "Bad Name"); err == nil {
		t.Error("an invalid command name was accepted")
	}
}

// said is everything ax prints for err: the "ax: ..." line of each failure
// and its "hint: ..." line, as report writes them.
func said(err error) string {
	if err == nil {
		return ""
	}
	return strings.Join(failure.Lines(err), "\n")
}

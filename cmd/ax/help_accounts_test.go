package main

import (
	"strings"
	"testing"

	"agenttricks/internal/host"
	"agenttricks/internal/login"
)

func TestHelpAccountsCoversTheTopicsFacts(t *testing.T) {
	out := commandOutput(t, testCLI(t), "help", "accounts")
	wants := []string{
		"ax account init bash|zsh|fish|pwsh", "never edits that file", "next launch", "--shell", "--project", "--everywhere",
		"claude-work", "OS secure store", "--delete-accounts", "--dry-run",
		"2.5 KB on Windows", "Google may flag switching accounts to get around quotas", "~/.config/anthropic", "Claude Desktop",
		"one login per computer",
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("ax help accounts lacks %q", want)
		}
	}
	for _, a := range login.Adapters() {
		if !strings.Contains(out, a.DisplayName()) {
			t.Errorf("ax help accounts does not cover %s", a.DisplayName())
		}
	}
	if strings.Contains(out, "{{") {
		t.Error("ax help accounts left a placeholder")
	}
}

func TestHostsMatrixHasAnAccountsRowForEveryHarness(t *testing.T) {
	out := commandOutput(t, testCLI(t), "help", "hosts")
	rows := strings.Count(out, "  Accounts:    ")
	if rows != len(host.Capabilities()) {
		t.Errorf("%d Accounts rows, want one per harness (%d)", rows, len(host.Capabilities()))
	}
	for _, c := range host.Capabilities() {
		cell := accountMatrixCell(c.Name)
		if _, err := login.Lookup(c.Name); err != nil && !strings.HasPrefix(cell, "none: ax account covers") {
			t.Errorf("%s: an uncovered harness reads %q", c.Name, cell)
		}
	}
	if cell := accountMatrixCell("agy"); !strings.Contains(cell, "one login per computer") {
		t.Errorf("Antigravity reads %q", cell)
	}
}

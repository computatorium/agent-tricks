package report

import (
	"strings"
	"testing"

	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

func testHarnesses() []usage.HarnessStatus {
	return []usage.HarnessStatus{
		{ID: "pi", Name: "pi", Binary: "pi", Installed: true, Files: 2, Requests: 14, Roots: []string{"~/.pi/agent/sessions"}},
		{ID: "claude", Name: "Claude Code", Binary: "claude", Installed: true, Login: []string{"claude", "auth", "login"}},
		{ID: "codex", Name: "Codex"},
		{ID: "antigravity", Name: "Antigravity", Installed: true, Opaque: true, Files: 3},
		{ID: "gemini", Name: "Gemini CLI", Opaque: true},
	}
}

func TestSetupListsEveryHarness(t *testing.T) {
	harnesses := testHarnesses()
	out := output(t, plainCaps, func(p *ui.Printer) { Setup(p, harnesses) })
	for _, h := range harnesses {
		mustContain(t, out, h.Name)
	}
	mustContain(t, out, "ready", "installed - no usage yet", "not installed", "stores no token counts on disk",
		"Claude Code: to sign in, run claude auth login", "--offline makes no request")
	mustNotContain(t, out, "Codex: to sign in", "Antigravity: to sign in", "reading from")
}

func TestSetupStatuses(t *testing.T) {
	want := []SetupStatus{SetupReady, SetupNoUsage, SetupNotInstalled, SetupOpaque, SetupNotInstalled}
	for i, h := range testHarnesses() {
		if got := StatusOf(h); got != want[i] {
			t.Errorf("%s: status %d, want %d", h.Name, got, want[i])
		}
	}
}

func TestSetupShowsPathsWhenWide(t *testing.T) {
	out := output(t, ui.Caps{Terminal: true, Unicode: true, Width: 120}, func(p *ui.Printer) { Setup(p, testHarnesses()) })
	mustContain(t, out, "reading from", "~/.pi/agent/sessions", "● ready", "○ installed · no usage yet", "· not installed")
}

func TestCleaned(t *testing.T) {
	out := output(t, plainCaps, func(p *ui.Printer) { Cleaned(p, []string{"events.json", "limits.json"}, "/cache/ax/usage") })
	mustContain(t, out, "Removed ax's usage cache from /cache/ax/usage", "events.json", "limits.json")
	out = output(t, plainCaps, func(p *ui.Printer) { Cleaned(p, nil, "/cache/ax/usage") })
	if strings.TrimSpace(out) != "Nothing to remove in /cache/ax/usage" {
		t.Errorf("empty clean = %q", out)
	}
}

package report

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"

	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

// hostile has an OSC clipboard write, a clear screen, a C1 CSI and a
// bidirectional override.
const hostile = "x\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b31m‮evil\n"

func assertSafe(t *testing.T, where, text string) {
	t.Helper()
	for _, r := range text {
		if r == '\n' {
			continue
		}
		if unicode.IsControl(r) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			t.Errorf("%s: output holds %U: %q", where, r, text)
			return
		}
	}
}

func hostileSnapshot() usage.Snapshot {
	s := piSnapshot()
	row := s.Stats.Models["claude-x"]
	s.Stats.Models = map[string]usage.Row{hostile: row}
	s.Stats.Projects = map[string]usage.Row{"/work/" + hostile: row}
	s.Stats.Accounts = map[string]usage.Row{"acct": row}
	s.Stats.Sessions = []usage.SessionRow{{ID: hostile, Harness: "pi", Project: "/work/" + hostile, Row: row, Model: hostile}}
	s.Accounts = []usage.Account{{Key: "acct", Label: hostile, Provider: "anthropic", Plan: hostile, Source: hostile}}
	return s
}

func TestHostileTextNeverReachesTheTerminal(t *testing.T) {
	s := hostileSnapshot()
	for _, by := range Bys() {
		out := output(t, richCaps, func(p *ui.Printer) { Breakdown(p, s, by) })
		assertSafe(t, "breakdown "+string(by), out)
		if by == ByModel && !strings.Contains(out, "evil") {
			t.Errorf("the visible text was dropped: %q", out)
		}
	}
	assertSafe(t, "card", output(t, richCaps, func(p *ui.Printer) { Card(p, s, CardOptions{}) }))
	assertSafe(t, "plans", output(t, richCaps, func(p *ui.Printer) { Plans(p, s) }))
}

func TestSafeJSONEscapesWhatATerminalWouldObey(t *testing.T) {
	raw, err := SafeJSON(map[string]string{"name": hostile + "\xff"})
	if err != nil {
		t.Fatal(err)
	}
	assertSafe(t, "json", string(raw))
	var back map[string]string
	if err := json.Unmarshal(raw, &back); err != nil || !strings.Contains(back["name"], "evil") {
		t.Fatalf("the text did not round-trip: %v %q", err, back)
	}
}

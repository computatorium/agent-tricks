package dash

import (
	"testing"
	"time"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// The CLI and dashboard use the same session, harness and project names.
func TestSessionTablesAgree(t *testing.T) {
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	s := usage.Snapshot{Now: at,
		Harnesses: []usage.HarnessStatus{{ID: "claude", Name: "Claude Code"}},
		Stats: usage.Stats{Sessions: []usage.SessionRow{{ID: "/logs/0123456789abcdef.jsonl", Harness: "claude", Surface: "cli", Project: "/work/alpha",
			Row: usage.Row{Cost: 1, Requests: 2, Last: at.Add(-time.Minute)}}}}}
	dash := sessionsGrid(s, true).rows[0].cells
	cli := report.BreakdownTable(s, report.BySession, true).Rows[0]
	want := []string{"0123456789ab", "Claude Code/cli", "alpha"}
	for i, text := range want {
		if dash[i].Plain() != text || cli[i].Plain() != text {
			t.Errorf("column %d: dash %q, cli %q, want %q", i, dash[i].Plain(), cli[i].Plain(), text)
		}
	}
}

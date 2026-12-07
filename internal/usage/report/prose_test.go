package report

import (
	"fmt"
	"testing"
	"time"

	"agenttricks/internal/testenv"
	"agenttricks/internal/usage"
)

// sessionSnapshot is richSnapshot with two sessions, one without a project.
func sessionSnapshot() usage.Snapshot {
	s := richSnapshot()
	row := usage.Row{Input: 2000, Output: 500, Cost: 0.1, Requests: 2, Last: testNow.Add(-time.Hour)}
	s.Stats.Sessions = []usage.SessionRow{
		{Row: row, ID: "0123456789abcdef.jsonl", Harness: "claude", Project: "/work/my project"},
		{Row: row, ID: "s2", Harness: "pi"},
	}
	return s
}

func TestEveryReportViewHasNoProseGaps(t *testing.T) {
	s := sessionSnapshot()
	for _, unicode := range []bool{true, false} {
		check := func(view string, texts ...string) {
			testenv.CheckProse(t, fmt.Sprintf("%s (unicode=%v)", view, unicode), texts...)
		}
		checkEntries := func(view string, entries []Entry) {
			for _, entry := range entries {
				check(view, entry.Label.Plain(), entry.Value.Plain())
			}
		}
		checkTable := func(view string, table Table) {
			for _, row := range table.Rows {
				for _, cell := range row {
					check(view, cell.Plain())
				}
			}
		}

		checkEntries("HeroRows", HeroRows(s, unicode))
		checkEntries("OpaqueEntries", OpaqueEntries(s))
		checkEntries("Pulse", Pulse(s.Stats, 60, unicode))
		checkTable("ModelsTable", ModelsTable(s.Stats, 5, true, unicode))
		checkTable("ModelsTable narrow", ModelsTable(s.Stats, 5, false, unicode))
		for _, by := range Bys() {
			checkTable("BreakdownTable "+string(by), BreakdownTable(s, by, unicode))
		}
		checkTable("SetupTable", SetupTable(s.Harnesses, true, unicode))
		checkTable("SetupTable narrow", SetupTable(s.Harnesses, false, unicode))
		notes := FooterNotes(s, unicode)
		for _, note := range notes {
			check("FooterNotes", note.Plain())
		}
		check("card notes line", joinNotes(notes, unicode).Plain())
	}
}

func TestSessionRowsKeepHarnessAndProjectInColumns(t *testing.T) {
	table := BreakdownTable(sessionSnapshot(), BySession, true)
	titles := make([]string, len(table.Columns))
	for i, column := range table.Columns {
		titles[i] = column.Title
	}
	if len(titles) < 3 || titles[1] != "harness" || titles[2] != "project" {
		t.Fatalf("columns = %v, want session, harness, project first", titles)
	}
	if len(table.Rows) != 2 || table.Rows[0][1].Plain() != "claude" || table.Rows[0][2].Plain() != "my project" {
		t.Fatalf("rows = %v", table.Rows)
	}
	for _, row := range table.Rows {
		if len(row) != len(table.Columns) {
			t.Errorf("row has %d cells for %d columns", len(row), len(table.Columns))
		}
	}
}

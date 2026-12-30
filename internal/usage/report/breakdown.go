package report

import (
	"cmp"
	"slices"

	"agenttricks/internal/enum"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

// By is what a breakdown groups usage by.
type By string

const (
	ByProvider By = "provider"
	ByAccount  By = "account"
	ByModel    By = "model"
	ByHarness  By = "harness"
	ByProject  By = "project"
	BySession  By = "session"
)

// Bys lists every By in display order.
func Bys() []By { return []By{ByProvider, ByAccount, ByModel, ByHarness, ByProject, BySession} }

// ParseBy parses a breakdown dimension.
func ParseBy(text string) (By, error) { return enum.Parse("breakdown", text, Bys()) }

// BreakdownRows are the rows of one grouping, highest spend first, without
// the rows the snapshot's filter thresholds drop.
func BreakdownRows(s usage.Snapshot, by By) []NamedRow {
	var rows []NamedRow
	stats := s.Stats
	switch by {
	case ByProvider:
		for id, row := range stats.Providers {
			rows = append(rows, NamedRow{Key: id, Name: ProviderName(id), Row: row})
		}
	case ByAccount:
		for key, row := range stats.Accounts {
			rows = append(rows, NamedRow{Name: AccountLabel(s, key), Row: row})
		}
	case ByModel:
		for name, row := range stats.Models {
			rows = append(rows, NamedRow{Key: name, Name: Clean(name), Row: row})
		}
	case ByHarness:
		for key, row := range stats.Harnesses {
			rows = append(rows, NamedRow{Name: HarnessName(s, key.Harness) + "/" + string(key.Surface), Row: row})
		}
	case ByProject:
		for path, row := range stats.Projects {
			rows = append(rows, NamedRow{Key: path, Name: projectName(path), Row: row})
		}
	case BySession:
		for _, session := range stats.Sessions {
			rows = append(rows, NamedRow{Name: Clean(ShortID(SessionID(session.ID))), Harness: Clean(SessionHarness(s, session)),
				Project: Clean(ProjectName(session.Project)), Row: session.Row})
		}
	}
	rows = slices.DeleteFunc(rows, func(r NamedRow) bool { return !s.Filter.KeepRow(r.Row) })
	slices.SortStableFunc(rows, func(a, b NamedRow) int {
		return cmp.Or(cmp.Compare(b.Row.Cost, a.Row.Cost), cmp.Compare(b.Row.Tokens(), a.Row.Tokens()), cmp.Compare(a.Name, b.Name))
	})
	return rows
}

// NamedRow is a breakdown row with the name it is shown under. A session row
// also carries its harness and project, which the table shows as columns.
type NamedRow struct {
	Key                    string `json:"-"` // raw value for drilldown, independent of display formatting
	Name, Harness, Project string
	Row                    usage.Row
}

func projectName(path string) string {
	if path == "" {
		return "(no project)"
	}
	return Clean(path)
}

// SessionHarness is the harness and surface a session ran in, as in
// "Claude Code/cli", which every session table shows alike.
func SessionHarness(s usage.Snapshot, session usage.SessionRow) string {
	name := HarnessName(s, session.Harness)
	if session.Surface == "" {
		return name
	}
	return name + "/" + string(session.Surface)
}

// BreakdownTable is the table for one grouping: tokens, requests, cost, cost
// per request, cache hit, subagent share and when it was last used.
func BreakdownTable(s usage.Snapshot, by By, unicode bool) Table {
	table := Table{Columns: []Column{{Title: string(by)}}}
	if by == BySession {
		table.Columns = append(table.Columns, Column{Title: "harness"}, Column{Title: "project"})
	}
	table.Columns = append(table.Columns, Column{Title: "tokens", Right: true}, Column{Title: "requests", Right: true},
		Column{Title: "cost", Right: true}, Column{Title: "per request", Right: true}, Column{Title: "cache hit", Right: true},
		Column{Title: "subagents", Right: true}, Column{Title: "last used", Right: true})
	for _, r := range BreakdownRows(s, by) {
		last := Parts(nil)
		if !r.Row.Last.IsZero() {
			last = P(ToneDim, Span(s.Now.Sub(r.Row.Last))+" ago")
		}
		subagents := P(ToneDim, Dash(unicode))
		if r.Row.SubagentCost > 0 {
			subagents = P(ToneNormal, Percent(r.Row.SubagentShare()))
		}
		cells := []Parts{P(ToneNormal, r.Name)}
		if by == BySession {
			cells = append(cells, P(ToneDim, r.Harness), P(ToneDim, r.Project))
		}
		table.Rows = append(table.Rows, append(cells,
			P(ToneNormal, Tokens(r.Row.Tokens())), P(ToneNormal, Count(r.Row.Requests)),
			P(ToneStrong, RowCost(r.Row, unicode)), P(ToneNormal, CostCell(r.Row.Priced, r.Row.CostPerRequest(), unicode)),
			P(ToneNormal, Percent(r.Row.CacheHit())), subagents, last))
	}
	return table
}

// Breakdown prints one table of usage grouped by provider, account, model,
// harness, project or session.
func Breakdown(p *ui.Printer, s usage.Snapshot, by By) {
	table := BreakdownTable(s, by, p.Caps().Unicode)
	p.Line("")
	p.Heading("Usage by " + string(by) + Dot(p.Caps().Unicode) + RangeName(s.Stats.Range))
	if len(table.Rows) == 0 {
		p.Note("no usage in this range")
		return
	}
	p.Line("")
	writeLines(p, tableLines(p, table, 0))
}

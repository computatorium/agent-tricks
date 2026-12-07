package dash

import (
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// lastActive is how long ago a row was last used, or nothing.
func lastActive(now usage.Snapshot, row usage.Row) (report.Parts, float64) {
	if row.Last.IsZero() {
		return nil, 0
	}
	return report.P(report.ToneDim, report.Span(now.Now.Sub(row.Last))+" ago"), float64(row.Last.Unix())
}

func subagentCell(row usage.Row, unicode bool) report.Parts {
	if row.SubagentCost <= 0 {
		return report.P(report.ToneDim, report.Dash(unicode))
	}
	return report.P(report.ToneNormal, report.Percent(row.SubagentShare()))
}

// sessionsGrid is each session with its cost, requests, subagent share,
// harness and when it was last active.
func sessionsGrid(s usage.Snapshot, unicode bool) grid {
	g := grid{columns: []report.Column{{Title: "session"}, {Title: "harness"}, {Title: "project"}, {Title: "model"},
		{Title: "cost", Right: true}, {Title: "requests", Right: true}, {Title: "subagents", Right: true}, {Title: "last active", Right: true}}}
	for _, session := range s.Stats.Sessions {
		if !s.Filter.KeepRow(session.Row) {
			continue
		}
		last, lastKey := lastActive(s, session.Row)
		g.rows = append(g.rows, rowOf(drill{usage.DimSession, session.ID}, []report.Parts{
			report.P(report.ToneStrong, report.Clean(report.ShortID(report.SessionID(session.ID)))),
			report.P(report.ToneNormal, report.Clean(report.SessionHarness(s, session))),
			report.P(report.ToneNormal, report.Clean(report.ProjectName(session.Project))), report.P(report.ToneNormal, session.Model),
			report.P(report.ToneStrong, report.CostCell(session.Priced, session.Cost, unicode)), report.P(report.ToneNormal, report.Count(session.Requests)),
			subagentCell(session.Row, unicode), last,
		}, map[int]float64{4: session.Cost, 5: float64(session.Requests), 6: session.SubagentShare(), 7: lastKey}))
	}
	return g
}

// projectsGrid is each project with its cost, tokens, requests and subagent share.
func projectsGrid(s usage.Snapshot, unicode bool) grid {
	g := grid{columns: []report.Column{{Title: "project"}, {Title: "cost", Right: true}, {Title: "tokens", Right: true},
		{Title: "requests", Right: true}, {Title: "subagents", Right: true}, {Title: "last active", Right: true}}}
	for _, item := range report.BreakdownRows(s, report.ByProject) {
		last, lastKey := lastActive(s, item.Row)
		g.rows = append(g.rows, rowOf(drill{usage.DimProject, projectPath(s, item.Name)}, []report.Parts{
			report.P(report.ToneStrong, item.Name), report.P(report.ToneStrong, report.CostCell(item.Row.Priced, item.Row.Cost, unicode)),
			report.P(report.ToneNormal, report.Tokens(item.Row.Tokens())), report.P(report.ToneNormal, report.Count(item.Row.Requests)),
			subagentCell(item.Row, unicode), last,
		}, map[int]float64{1: item.Row.Cost, 2: float64(item.Row.Tokens()), 3: float64(item.Row.Requests), 4: item.Row.SubagentShare(), 5: lastKey}))
	}
	return g
}

// projectPath is the project's path for a name BreakdownRows shows; the
// stand-in for no project selects nothing.
func projectPath(s usage.Snapshot, name string) string {
	if _, known := s.Stats.Projects[name]; known {
		return name
	}
	return ""
}

package dash

import (
	"strings"

	"agenttricks/internal/activity"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// The detail pane also opens on the rows of the agents screen. They are not
// filter dimensions: a session there is matched by harness and ID, a run by
// its ID.
const (
	dimWork usage.Dimension = "work"
	dimRun  usage.Dimension = "run"
)

const workSeparator = "\x00"

// splitWork reads the value of a session row: the harness and the session ID.
func splitWork(value string) (harness, id string, ok bool) { return strings.Cut(value, workSeparator) }

// agentRows are the rows of the agents screen that Enter opens: the sessions,
// then the ax runs.
type agentRows struct {
	sessions []report.WorkRow
	runs     []activity.Run
}

func agentRowsOf(s usage.Snapshot, w activity.Overview) agentRows {
	return agentRows{sessions: report.WorkRows(s, w, s.Now), runs: w.Runs}
}

func (a agentRows) count() int { return len(a.sessions) + len(a.runs) }

// drill is what the detail pane shows for row i.
func (a agentRows) drill(i int) drill {
	if i < len(a.sessions) {
		row := a.sessions[i]
		return drill{dimension: dimWork, value: row.Harness + workSeparator + row.Session}
	}
	return drill{dimension: dimRun, value: a.runs[i-len(a.sessions)].ID}
}

// moveAgents moves the selection with the movement keys. At either end of the
// rows the same keys scroll the screen, so the sections around the tables stay
// reachable.
func (m *model) moveAgents(key tui.Key) {
	by := scrollBy(key)
	count := agentRowsOf(m.snap, m.work).count()
	next := min(max(m.agentSel+by, 0), count-1)
	if count == 0 || next == m.agentSel {
		m.scroll[screenAgents] = max(m.scroll[screenAgents]+by, 0)
		return
	}
	m.agentSel, m.agentFollow = next, true
}

// followAgent scrolls the agents screen so that the selected row, with the
// header above it, is in view; it does so once per move so that scrolling by
// hand is not undone.
func (m *model) followAgent(height int) {
	if !m.agentFollow || m.agentSel >= len(m.agentAnchors) {
		return
	}
	m.agentFollow = false
	at, offset := m.agentAnchors[m.agentSel], m.scroll[screenAgents]
	switch {
	case at-1 < offset:
		m.scroll[screenAgents] = max(at-1, 0)
	case at >= offset+height:
		m.scroll[screenAgents] = at - height + 1
	}
}

// drawAgents shows the work in progress as a scrolling screen whose sessions
// and runs can be selected.
func (m *model) drawAgents(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	m.agentSel = min(max(m.agentSel, 0), max(agentRowsOf(m.snap, m.work).count()-1, 0))
	lines := m.linesFor(screenAgents, theme, r.W, func() []line {
		lines, anchors := workLines(theme, m.snap, m.work, r.W, m.agentSel)
		m.agentAnchors = anchors
		return lines
	})
	m.followAgent(r.H)
	m.scroll[screenAgents] = drawLines(b, r, theme, lines, m.scroll[screenAgents])
}

// markRow reverses the row of a table laid out as lines, the header being the
// first line.
func markRow(table []line, row int) {
	if row < 0 || row+1 >= len(table) {
		return
	}
	for i := range table[row+1] {
		table[row+1][i].Style = table[row+1][i].Style.With(tui.AttrReverse)
	}
}

// anchorsFor are the lines of the rows of a table that starts at line first.
func anchorsFor(first, rows int) []int {
	out := make([]int, rows)
	for i := range out {
		out[i] = first + 1 + i
	}
	return out
}

// work shows a session of the agents screen: what its hooks reported and what
// its log holds.
func (p *pane) work(value string) {
	harness, id, _ := splitWork(value)
	var row report.WorkRow
	found := false
	for _, candidate := range report.WorkRows(p.snap, p.activity, p.snap.Now) {
		if candidate.Harness == harness && candidate.Session == id {
			row, found = candidate, true
		}
	}
	if !found {
		p.gone()
		return
	}
	dot := report.Dot(p.unicode())
	p.text("harness", report.HarnessName(p.snap, row.Harness))
	p.text("session", row.Session)
	p.text("project", row.Project)
	p.text("model", row.Model)
	if row.State != "" {
		state := string(row.State)
		if !row.Since.IsZero() {
			state += dot + "for " + report.Span(p.snap.Now.Sub(row.Since))
		}
		p.text("state", state)
	}
	if n := p.subagents(harness, id); n > 0 {
		p.text("subagents", report.Count(n)+" finished")
	}
	if !row.Seen.IsZero() {
		p.text("last report", report.Span(p.snap.Now.Sub(row.Seen))+" ago")
	}
	if logged, ok := sessionOf(p.snap, harness, id); ok {
		p.rowFields(logged.Row)
	}
	p.section("Sources")
	if row.State != "" {
		p.dim("state from the ax hooks of " + report.HarnessName(p.snap, row.Harness))
	}
	if row.Requests > 0 {
		p.dim("usage from the session log")
	}
}

func (p *pane) subagents(harness, id string) int {
	for _, live := range p.activity.Live {
		if live.Harness == harness && report.SessionID(live.Session) == id {
			return live.Subagents
		}
	}
	return 0
}

// sessionOf is the usage session of a harness with the ID the hooks use.
func sessionOf(s usage.Snapshot, harness, id string) (usage.SessionRow, bool) {
	for _, session := range s.Stats.Sessions {
		if session.Harness == harness && report.SessionID(session.ID) == id {
			return session, true
		}
	}
	return usage.SessionRow{}, false
}

// run shows an ax run: its task, where it stands, its steps and the command
// that continues it.
func (p *pane) run(id string) {
	var run activity.Run
	found := false
	for _, candidate := range p.activity.Runs {
		if candidate.ID == id {
			run, found = candidate, true
		}
	}
	if !found {
		p.gone()
		return
	}
	dot := report.Dot(p.unicode())
	p.text("task", report.Clean(run.Task))
	p.text("run", run.ID)
	p.text("state", string(run.State))
	p.text("project", run.Project)
	p.text("host", run.Host)
	p.text("started", report.Span(p.snap.Now.Sub(run.Started))+" ago")
	p.text("updated", report.Span(p.snap.Now.Sub(run.Updated))+" ago")
	if run.Steps.Total > 0 {
		steps := report.Count(run.Steps.Done) + " of " + report.Count(run.Steps.Total) + " done"
		p.text("steps", steps+dot+report.Count(run.Steps.Running)+" running"+dot+report.Count(run.Steps.Failed)+" failed")
	}
	if run.Error != "" {
		p.field("error", report.P(report.ToneBad, run.Error))
	}
	if run.Next != "" {
		p.field("next", report.P(report.ToneAccent, run.Next))
	}
	p.section("Sources")
	p.dim("the run's record in the project's ax state")
}

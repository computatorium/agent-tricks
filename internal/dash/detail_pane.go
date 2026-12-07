package dash

import (
	"cmp"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

// screenDetail keys the detail pane's cached lines; it is not a screen.
const screenDetail screenID = "detail"

// openDetail opens the detail pane on the selected row of the screen. A row
// that stands for nothing opens nothing.
func (m *model) openDetail() {
	if d, ok := m.selectedDrill(); ok {
		m.detail, m.detailScroll, m.mode = d, 0, modeDetail
	}
}

// selectedDrill is what the selected row of the screen stands for.
func (m *model) selectedDrill() (drill, bool) {
	if m.screen == screenAgents {
		rows := agentRowsOf(m.snap, m.work)
		if m.agentSel < 0 || m.agentSel >= rows.count() {
			return drill{}, false
		}
		return rows.drill(m.agentSel), true
	}
	_, rows, ok := m.tableData(m.tableKey())
	t := m.tableFor(m.tableKey())
	if !ok || t.Selected < 0 || t.Selected >= len(rows) || rows[t.Selected].drill.value == "" {
		return drill{}, false
	}
	return rows[t.Selected].drill, true
}

// detailKey drives the pane: Enter filters every screen to the row, Esc,
// Backspace and q go back, the movement keys scroll, and the keys that work
// everywhere work here too.
func (m *model) detailKey(key tui.Key) {
	m.status = ""
	b, ok := findDetail(key)
	if !ok {
		return
	}
	switch b.act {
	case actBack:
		m.mode = modeNone
	case actDetailFilter:
		if m.applyDrill(m.detail) {
			m.mode = modeNone
		}
	case actMove:
		m.detailScroll = max(m.detailScroll+scrollBy(key), 0)
	case actRefresh, actRangeNumber, actRangeStep:
		m.perform(b, key) // the pane stays open and shows the new data
	default:
		m.mode = modeNone
		m.perform(b, key)
	}
}

// applyDrill narrows the filter to a row's value, on every screen, and
// reports whether it did. The value must equal the row's, so that gpt-5 does
// not also bring in gpt-5-mini.
func (m *model) applyDrill(d drill) bool {
	d, why := m.filterTarget(d)
	if why != "" {
		m.status = why
		return false
	}
	m.remember()
	if err := m.filter.SetExact(string(d.dimension), d.value); err != nil {
		m.status = err.Error()
		return false
	}
	m.tableFor(m.tableKey()).Selected = 0
	return true
}

// filterTarget maps a live session to its usage log and explains why rows
// without a usage target cannot narrow the filter.
func (m *model) filterTarget(d drill) (drill, string) {
	switch d.dimension {
	case usage.DimAccount:
		if a, ok := accountRecord(m.snap, m.logins, d.value); ok && a.RegistryOnly {
			return d, "no usage is linked to this login yet"
		}
	case dimRun:
		return d, "an ax run has no usage to filter by; Esc goes back"
	case dimWork:
		harness, id, _ := splitWork(d.value)
		logged, ok := sessionOf(m.snap, harness, id)
		if !ok {
			return d, "no usage is logged for this session yet; Esc goes back"
		}
		return drill{dimension: usage.DimSession, value: logged.ID}, ""
	}
	return d, ""
}

// drawDetail shows everything about the opened row in place of the screen: a
// title, then wrapped lines that scroll.
func (m *model) drawDetail(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	title := cmp.Or(detailTitle(m.snap, m.logins, m.detail), string(m.detail.dimension)+" "+m.detail.value)
	head, body := r.Rows(1)
	tui.DrawText(b, head, title, theme.Header, tui.AlignLeft, theme)
	lines := m.linesFor(screenDetail, theme, body.W, func() []line { return detailLines(theme, m.snap, m.work, m.logins, m.detail, body.W) })
	m.detailScroll = drawLines(b, body, theme, lines, m.detailScroll)
}

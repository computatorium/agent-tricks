package dash

import (
	"fmt"
	"strings"
	"time"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const (
	minWidth  = 24
	minHeight = 6
)

// drawFrame composes one frame: header with the filter, tab strip with the
// range, the screen, the footer, then any overlay. It only reads the model's
// snapshot; nothing here queries the engine.
func (m *model) drawFrame(b *tui.Buffer, theme tui.Theme, now time.Time) {
	bounds := b.Bounds()
	if bounds.W < minWidth || bounds.H < minHeight {
		tui.DrawText(b, bounds.Row(0), "terminal too small", theme.Warn, tui.AlignLeft, theme)
		return
	}
	header, rest := bounds.Rows(1)
	tabs, rest := rest.Rows(1)
	body, footer := rest.Rows(rest.H - 1)
	m.drawHeader(b, header, theme, now)
	m.drawTabs(b, tabs, theme)
	if m.mode == modeLayout {
		m.drawLayoutEditor(b, body, theme)
	} else {
		m.drawBody(b, body, theme, now)
	}
	m.drawFooter(b, footer, theme)
	switch m.mode {
	case modeHelp:
		m.drawHelp(b, theme)
	case modeFilter:
		m.drawFilterBox(b, theme)
	case modePickDimension, modePickValue:
		m.drawPicker(b, theme)
	case modeEdit:
		m.drawEditor(b, theme)
	case modePalette:
		m.drawPalette(b, theme)
	}
}

// drawHeader shows the product, the active filter in words, budget alerts and
// the clock.
func (m *model) drawHeader(b *tui.Buffer, r tui.Rect, theme tui.Theme, now time.Time) {
	right, dot := now.Format("15:04:05"), report.Dot(theme.Unicode)
	style := theme.Dim
	if !m.loaded.Load() {
		right = fmt.Sprintf("reading logs %d%%%s%s", int(m.fraction()*100), dot, right)
	}
	if alert, tone := m.budgetAlert(theme); alert != "" {
		right, style = alert+dot+right, tone
	}
	rightWidth := min(tui.TextWidth(right), r.W/2)
	left, clock := r.Columns(r.W - rightWidth)
	tui.DrawText(b, clock, right, style, tui.AlignRight, theme)
	tui.DrawSpans(b, left, []tui.Span{
		{Text: "ax dash", Style: theme.Accent.With(tui.AttrBold)},
		{Text: dot + m.activeFilter().Describe(), Style: theme.Text},
	}, theme)
}

// budgetAlert names the budget that is past its warning level, worst first.
func (m *model) budgetAlert(theme tui.Theme) (string, tui.Style) {
	var worst usage.BudgetStatus
	for _, status := range m.snap.Budgets {
		if status.Level != usage.BudgetExceeded && status.Level != usage.BudgetWarn || status.Limit <= 0 {
			continue
		}
		if worst.Level == "" || status.Level == usage.BudgetExceeded && worst.Level == usage.BudgetWarn ||
			status.Level == worst.Level && status.Spent/status.Limit > worst.Spent/worst.Limit {
			worst = status
		}
	}
	if worst.Level == "" {
		return m.lastNote(), theme.Warn
	}
	style := theme.Warn
	if worst.Level == usage.BudgetExceeded {
		style = theme.Bad
	}
	return fmt.Sprintf("%s budget %d%%", worst.Period, int(100*worst.Spent/worst.Limit)), style
}

// drawTabs shows the screens and, on the right, the range.
func (m *model) drawTabs(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	tabs := make([]tui.Tab, 0, len(screenList()))
	for _, spec := range screenList() {
		tabs = append(tabs, tui.Tab{Label: spec.title, Key: spec.letter})
	}
	used := tui.DrawKeyedTabs(b, r, tabs, screenIndex(m.screen), theme)
	var ranges []string
	for _, rng := range usage.Ranges() {
		label := string(rng)
		if rng == m.rng {
			label = "[" + label + "]"
		}
		ranges = append(ranges, label)
	}
	text := strings.Join(ranges, " ")
	if room := r.W - used - 2; room >= tui.TextWidth(text) {
		tui.DrawText(b, r, text, theme.Accent, tui.AlignRight, theme)
	}
}

func (m *model) drawBody(b *tui.Buffer, r tui.Rect, theme tui.Theme, now time.Time) {
	if m.mode == modeDetail {
		m.drawDetail(b, r, theme)
		return
	}
	switch m.screen {
	case screenOverview:
		m.drawOverview(b, r, theme, now)
	case screenAgents:
		m.drawAgents(b, r, theme)
	case screenPlans:
		m.drawPlans(b, r, theme)
	case screenSettings:
		m.drawSettings(b, r, theme)
	default:
		m.drawTable(b, r, theme)
	}
}

// drawTable shows the table of the current screen with its sort and selection.
func (m *model) drawTable(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	g, rows, ok := m.tableData(m.tableKey())
	if !ok {
		return
	}
	state := m.sortFor(m.tableKey())
	t := m.tableFor(m.tableKey())
	tableOf(t, theme, g, rows, state)
	t.Draw(b, r, theme)
	if len(rows) == 0 && r.H > 1 {
		tui.DrawText(b, r.Row(1), m.emptyMessage(), theme.Dim, tui.AlignLeft, theme)
	}
}

// emptyMessage says why a table has no rows.
func (m *model) emptyMessage() string {
	switch {
	case !m.ready():
		return "reading usage logs…"
	case m.screen == screenAccounts:
		return "no logins or API keys found; ax usage setup shows what ax can read"
	}
	return "no usage in this range"
}

func (m *model) drawFooter(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	if m.status != "" {
		tui.DrawText(b, r, m.status, theme.Warn, tui.AlignLeft, theme)
		return
	}
	if m.mode == modeLayout {
		tui.DrawText(b, r, "Enter save  Esc cancel", theme.Dim, tui.AlignLeft, theme)
		return
	}
	text := footerHints(screenSpecOf(m.screen), m.mode == modeDetail, r.W, theme.Unicode)
	tui.DrawText(b, r, text, theme.Dim, tui.AlignLeft, theme)
}

package dash

import (
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// preset is a question the dashboard answers by opening a screen with a
// filter. An empty query leaves the filter and the range as they are.
type preset struct {
	question string
	screen   screenID
	query    string // filter text, with a range term when the question has one
}

// presets are the questions the palette offers after the screens. Each query
// is filter text, so it is checked by the same parser as the filter box.
func presets() []preset {
	return []preset{
		{"What did subagents cost this week?", screenSessions, "7d subagent:yes"},
		{"Which models cost most this month?", screenModels, "30d"},
		{"What did API keys cost today?", screenAccounts, "today billing:metered"},
		{"Which sessions cost over $1 today?", screenSessions, "today cost>1"},
		{"Am I near a limit?", screenPlans, ""},
		{"What is waiting for me?", screenAgents, ""},
	}
}

// paletteItem is one line of the palette: what it is, a dim hint after it,
// and what running it does.
type paletteItem struct {
	title string
	hint  string
	run   func(*model)
}

// palette is the open command palette: the typed query and the items that
// match it.
type palette struct {
	input *tui.Input
	all   []paletteItem
	pick  *tui.PickList
	shown []paletteItem
}

// paletteItems lists the screens with their questions, then the preset
// questions, then the ranges and refresh.
func paletteItems() []paletteItem {
	var items []paletteItem
	for _, spec := range screenList() {
		items = append(items, paletteItem{title: spec.title, hint: spec.question, run: func(m *model) { m.screen = spec.id }})
	}
	for _, p := range presets() {
		items = append(items, paletteItem{title: p.question, hint: strings.TrimSpace(string(p.screen) + " " + p.query), run: func(m *model) { m.runPreset(p) }})
	}
	for i, r := range usage.Ranges() {
		items = append(items, paletteItem{title: "Range " + string(r), hint: string(rune('1' + i)), run: func(m *model) { m.rng = r }})
	}
	return append(items,
		paletteItem{title: "Edit dashboard widgets", hint: "w on overview", run: (*model).openLayoutEditor},
		paletteItem{title: "Refresh now", hint: "r", run: (*model).requestRefresh},
	)
}

// runPreset opens a preset's screen with its filter and range.
func (m *model) runPreset(p preset) {
	if p.query != "" {
		parsed, err := usage.ParseFilter(p.query)
		if err != nil {
			m.status = err.Error()
			return
		}
		if parsed.Range != "" {
			m.rng, parsed.Range = parsed.Range, ""
		}
		m.remember()
		m.filter = parsed
	}
	m.screen = p.screen
	m.tableFor(m.tableKey()).Selected = 0
}

func (m *model) openPalette() {
	p := &palette{input: tui.NewInput(""), all: paletteItems()}
	p.refilter()
	m.mode, m.palette = modePalette, p
}

// refilter keeps the items whose title or hint contains every word typed.
func (p *palette) refilter() {
	words := strings.Fields(strings.ToLower(p.input.Value()))
	p.shown, p.pick = nil, &tui.PickList{}
	for _, item := range p.all {
		text := strings.ToLower(item.title + " " + item.hint)
		if hasAll(text, words) {
			p.shown = append(p.shown, item)
			p.pick.Items = append(p.pick.Items, item.title) // the labels are set when drawn, with the theme's dot
		}
	}
}

func hasAll(text string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// paletteKey types into the query, moves over the matches and runs one.
func (m *model) paletteKey(key tui.Key) {
	p := m.palette
	switch key.Code {
	case tui.KeyEscape:
		m.mode = modeNone
	case tui.KeyEnter:
		if p.pick.Selected < len(p.shown) {
			item := p.shown[p.pick.Selected]
			m.mode = modeNone
			item.run(m)
		}
	case tui.KeyUp, tui.KeyDown, tui.KeyPageUp, tui.KeyPageDown:
		p.pick.Handle(key)
	default:
		if p.input.Handle(key) {
			p.refilter()
		}
	}
}

// drawPalette shows the query and the matching items.
func (m *model) drawPalette(b *tui.Buffer, theme tui.Theme) {
	p, bounds := m.palette, b.Bounds()
	dot := report.Dot(theme.Unicode)
	height := min(len(p.shown)+4, bounds.H-2)
	inner := tui.DrawOverlay(b, bounds, min(bounds.W-2, 84), height, overlayTitle(theme, "Commands", "Enter runs", "Esc closes"), theme)
	p.input.Draw(b, inner.Row(0), true, theme)
	if len(p.shown) == 0 {
		tui.DrawText(b, inner.Row(2), "nothing matches; Esc closes", theme.Dim, tui.AlignLeft, theme)
		return
	}
	p.pick.Labels = make([]string, len(p.shown))
	for i, item := range p.shown {
		p.pick.Labels[i] = item.title + dot + item.hint
	}
	p.pick.Draw(b, tui.Rect{X: inner.X, Y: inner.Y + 2, W: inner.W, H: max(inner.H-2, 0)}, theme)
}

package dash

import (
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// helpEntry is one line of the help: what to press or type, and what it does.
type helpEntry struct {
	heading string
	keys    string
	text    string
}

// helpEntries is generated from the screen and key tables and the filter
// dimensions, so the help cannot drift from what the keys do: the screen's
// question, the keys that work on this screen, the keys that work everywhere,
// then the filter terms.
func helpEntries(spec screenSpec) []helpEntry {
	entries := []helpEntry{{heading: spec.question}}
	if own := keyEntries(func(b binding) bool { return b.scope != scopeAll && b.appliesTo(spec) }); len(own) > 0 {
		entries = append(entries, helpEntry{heading: "Keys on this screen"})
		entries = append(entries, own...)
	}
	if spec.kind == kindTable {
		entries = append(entries, helpEntry{heading: "Keys in the detail pane, opened with " + openKeys()})
		entries = append(entries, keyEntries(func(b binding) bool { return b.scope == scopeDetail })...)
	}
	entries = append(entries, helpEntry{heading: "Keys everywhere"})
	entries = append(entries, keyEntries(func(b binding) bool { return b.scope == scopeAll })...)
	entries = append(entries, helpEntry{heading: "Filter terms, typed after /"})
	for _, row := range filterRows() {
		entries = append(entries, helpEntry{keys: row.Keys, text: row.Text})
	}
	return entries
}

// openKeys names the keys that open the detail pane, from the key table.
func openKeys() string {
	for _, b := range bindings() {
		if b.act == actOpen {
			return b.name
		}
	}
	return ""
}

func keyEntries(match func(binding) bool) []helpEntry {
	var entries []helpEntry
	for _, b := range bindings() {
		if match(b) {
			entries = append(entries, helpEntry{keys: b.name, text: b.text})
		}
	}
	return entries
}

// filterRows are the filter terms with what they mean: one per dimension,
// then the forms that apply to all of them.
func filterRows() []ReferenceRow {
	var rows []ReferenceRow
	var aliasKeys, aliasMeanings []string
	for _, d := range usage.Dimensions() {
		rows = append(rows, ReferenceRow{d.Example(), d.Summary()})
		for _, alias := range d.Aliases() {
			aliasKeys = append(aliasKeys, alias+":")
			aliasMeanings = append(aliasMeanings, alias+" is "+string(d))
		}
	}
	return append(rows,
		ReferenceRow{"! or -", "in front of a term excludes it: !model:haiku*"},
		ReferenceRow{"a b", "terms are all required; commas inside a term are alternatives"},
		ReferenceRow{"opus", "a bare word matches a provider, account, model, harness or project anywhere"},
		ReferenceRow{"model:opus", "text matches inside a value; * and ? are wildcards, as in model:opus*"},
		ReferenceRow{"model:=gpt-5", "= in front of a value matches it whole: gpt-5 and not gpt-5-mini"},
		ReferenceRow{`project:"my project"`, `quotes keep spaces and commas in a value; \" is a quote inside them`},
		ReferenceRow{"today 7d 30d all", "bare range words set the period"},
		ReferenceRow{strings.Join(aliasKeys, " "), "other names for a dimension: " + strings.Join(aliasMeanings, ", ")})
}

// overlayTitle joins an overlay's name and its key hints with dots.
func overlayTitle(theme tui.Theme, name string, hints ...string) string {
	dot := report.Dot(theme.Unicode)
	return name + dot + strings.Join(hints, dot)
}

func (m *model) helpKey(key tui.Key) {
	switch {
	case key.Code == tui.KeyEscape || key.Is('?') || key.Is('q'):
		m.mode = modeNone
	default:
		m.help = max(m.help+scrollBy(key), 0)
	}
}

func (m *model) drawHelp(b *tui.Buffer, theme tui.Theme) {
	bounds := b.Bounds()
	inner := tui.DrawOverlay(b, bounds, min(bounds.W-2, 84), bounds.H-2, overlayTitle(theme, "Help", "Esc closes"), theme)
	entries := helpEntries(screenSpecOf(m.screen))
	m.help = min(m.help, max(len(entries)-inner.H, 0))
	keyWidth := 0
	for _, e := range entries {
		keyWidth = max(keyWidth, tui.TextWidth(e.keys))
	}
	keyWidth = min(keyWidth, inner.W/2)
	for y := 0; y < inner.H && m.help+y < len(entries); y++ {
		e, line := entries[m.help+y], inner.Row(y)
		if e.heading != "" {
			tui.DrawText(b, line, e.heading, theme.Header, tui.AlignLeft, theme)
			continue
		}
		keys, rest := line.Columns(keyWidth)
		tui.DrawText(b, keys, e.keys, theme.Accent, tui.AlignLeft, theme)
		_, text := rest.Columns(2)
		tui.DrawText(b, text, e.text, theme.Text, tui.AlignLeft, theme)
	}
}

// drawFilterBox shows the filter being typed, what it means and what is wrong
// with it.
func (m *model) drawFilterBox(b *tui.Buffer, theme tui.Theme) {
	bounds := b.Bounds()
	inner := tui.DrawOverlay(b, bounds, min(bounds.W-2, 76), 8, overlayTitle(theme, "Filter", "Enter applies", "Esc cancels"), theme)
	m.input.Draw(b, inner.Row(0), true, theme)
	parsed, err := usage.ParseFilter(m.input.Value())
	if err != nil {
		tui.DrawText(b, inner.Row(2), err.Error(), theme.Bad, tui.AlignLeft, theme)
	} else {
		parsed.Range = ""
		if parsed.IsZero() && m.rng != "" {
			parsed.Range = m.rng
		}
		tui.DrawText(b, inner.Row(2), parsed.Describe(), theme.Good, tui.AlignLeft, theme)
	}
	for i, d := range []usage.Dimension{usage.DimProvider, usage.DimModel, usage.DimCost} {
		tui.DrawText(b, inner.Row(3+i), "for example "+d.Example(), theme.Faint, tui.AlignLeft, theme)
	}
}

// drawPicker shows the picker's list: dimensions, then values of one.
func (m *model) drawPicker(b *tui.Buffer, theme tui.Theme) {
	bounds := b.Bounds()
	title := overlayTitle(theme, "Filter by…", "Enter picks", "Esc cancels")
	if m.mode == modePickValue {
		title = overlayTitle(theme, "Filter "+string(m.pickDim), "Enter picks", "Esc cancels")
	}
	height := min(max(len(m.pick.Items), 1)+2, bounds.H-2)
	inner := tui.DrawOverlay(b, bounds, min(bounds.W-2, 60), height, title, theme)
	if len(m.pick.Items) == 0 {
		text := "nothing in the data to pick"
		if m.pickLoading {
			text = "reading the values"
		}
		tui.DrawText(b, inner.Row(0), text, theme.Dim, tui.AlignLeft, theme)
		return
	}
	m.pick.Draw(b, inner, theme)
}

// drawEditor shows the setting being edited with what it accepts and any
// reason the registry refused the value.
func (m *model) drawEditor(b *tui.Buffer, theme tui.Theme) {
	e, bounds := m.edit, b.Bounds()
	rows := 5
	if e.pick != nil {
		rows += len(e.pick.Items)
	}
	inner := tui.DrawOverlay(b, bounds, min(bounds.W-2, 76), min(rows+2, bounds.H-2), overlayTitle(theme, e.spec.Name, "Enter saves", "Esc cancels"), theme)
	tui.DrawText(b, inner.Row(0), e.spec.Meaning, theme.Dim, tui.AlignLeft, theme)
	tui.DrawText(b, inner.Row(1), "accepts "+e.spec.Accepts()+"; default "+displayDefault(e.spec.Default), theme.Faint, tui.AlignLeft, theme)
	body := tui.Rect{X: inner.X, Y: inner.Y + 3, W: inner.W, H: inner.H - 4}
	switch {
	case e.isInput():
		e.input.Draw(b, body.Row(0), true, theme)
		if problem := e.problem(); problem != "" {
			tui.DrawText(b, body.Row(1), problem, theme.Bad, tui.AlignLeft, theme)
		}
	case e.isList():
		drawChecklist(b, body, theme, e)
	default:
		e.pick.Draw(b, body, theme)
	}
	if e.err != "" {
		tui.DrawText(b, inner.Row(inner.H-1), "refused: "+e.err, theme.Bad, tui.AlignLeft, theme)
	}
}

func displayDefault(value string) string {
	if value == "" {
		return "(empty)"
	}
	return value
}

// drawChecklist draws the members of a list setting with a box each; Space
// toggles the one under the cursor.
func drawChecklist(b *tui.Buffer, r tui.Rect, theme tui.Theme, e *editor) {
	shown := &tui.PickList{Selected: e.pick.Selected}
	for _, item := range e.pick.Items {
		box := "[ ] "
		if e.checked[item] {
			box = "[x] "
		}
		shown.Items = append(shown.Items, box+item)
	}
	shown.Draw(b, r, theme)
}

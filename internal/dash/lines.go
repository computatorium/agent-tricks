package dash

import (
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage/report"
)

// line is one line of a scrolling screen.
type line []tui.Span

// entryLine is a labelled row, the label padded to a column.
func entryLine(theme tui.Theme, e report.Entry, labelWidth int) line {
	label := tui.Pad(e.Label.Plain(), labelWidth+1, tui.AlignLeft, theme.Glyph(tui.GlyphEllipsis))
	first := report.ToneNormal
	if len(e.Label) > 0 {
		first = e.Label[0].Tone
	}
	return append(line{{Text: label, Style: styleOf(theme, first)}}, spans(theme, e.Value)...)
}

// tableLines lays a report table out as lines indented by indent: columns as
// wide as their widest cell, a dim header over the rows.
func tableLines(theme tui.Theme, t report.Table, indent int) []line {
	widths := make([]int, len(t.Columns))
	for i, c := range t.Columns {
		widths[i] = tui.TextWidth(c.Title)
	}
	for _, row := range t.Rows {
		for i, cell := range row {
			widths[i] = max(widths[i], cell.Width())
		}
	}
	pad := strings.Repeat(" ", indent)
	cells := func(texts []report.Parts, header bool) line {
		out := line{{Text: pad}}
		for i, c := range t.Columns {
			align := tui.AlignLeft
			if c.Right {
				align = tui.AlignRight
			}
			parts, style := texts[i], theme.Text
			if header {
				parts, style = report.P(report.ToneDim, c.Title), theme.Dim
			}
			if len(parts) > 0 && !header {
				style = styleOf(theme, parts[0].Tone)
			}
			out = append(out, tui.Span{Text: tui.Pad(parts.Plain(), widths[i], align, "") + "  ", Style: style})
		}
		return out
	}
	lines := []line{cells(make([]report.Parts, len(t.Columns)), true)}
	for _, row := range t.Rows {
		lines = append(lines, cells(row, false))
	}
	return lines
}

// drawLines draws lines from offset, clamping the offset so the last page is
// full, and returns the offset used.
func drawLines(b *tui.Buffer, r tui.Rect, theme tui.Theme, lines []line, offset int) int {
	offset = min(max(offset, 0), max(len(lines)-r.H, 0))
	for y := 0; y < r.H && offset+y < len(lines); y++ {
		tui.DrawSpans(b, r.Row(y), lines[offset+y], theme)
	}
	return offset
}

// linesKey is everything a scrolling screen's lines depend on besides the
// theme's colours: when it is unchanged the lines are reused. The clock is
// not in it; the snapshot and the activity overview carry their own times.
type linesKey struct {
	width   int
	snap    uint64
	work    uint64
	logins  uint64
	sources bool
	unicode bool
	drill   drill // the row of the detail pane
	sel     int   // the selected row of the agents screen
}

type linesEntry struct {
	key   linesKey
	lines []line
}

// linesFor returns the lines of a scrolling screen, building them only when
// the key changed since they were last built.
func (m *model) linesFor(id screenID, theme tui.Theme, width int, build func() []line) []line {
	key := linesKey{width: width, snap: m.snapSeq, work: m.workSeq, logins: m.loginSeq, sources: m.sources, unicode: theme.Unicode}
	switch id {
	case screenDetail:
		key.drill = m.detail
	case screenAgents:
		key.sel = m.agentSel
	}
	if e, ok := m.linesMemo[id]; ok && e.key == key {
		return e.lines
	}
	lines := build()
	m.linesMemo[id] = linesEntry{key: key, lines: lines}
	return lines
}

// textLine is a line of one tone.
func textLine(theme tui.Theme, tone report.Tone, text string) line {
	return line{{Text: text, Style: styleOf(theme, tone)}}
}

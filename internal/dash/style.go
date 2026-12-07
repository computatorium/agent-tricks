package dash

import (
	"agenttricks/internal/tui"
	"agenttricks/internal/usage/report"
)

// styleOf is the theme's style for a tone.
func styleOf(theme tui.Theme, tone report.Tone) tui.Style { return theme.Tone(tone) }

// spans turns toned text into styled pieces.
func spans(theme tui.Theme, parts report.Parts) []tui.Span {
	out := make([]tui.Span, len(parts))
	for i, part := range parts {
		out[i] = tui.Span{Text: part.Text, Style: styleOf(theme, part.Tone)}
	}
	return out
}

// drawParts draws toned text on the region's first row and returns the
// columns used.
func drawParts(b *tui.Buffer, r tui.Rect, theme tui.Theme, parts report.Parts) int {
	return tui.DrawSpans(b, r, spans(theme, parts), theme)
}

// cellOf flattens toned text to one table cell, styled by its first tone.
func cellOf(theme tui.Theme, parts report.Parts) tui.TableCell {
	if len(parts) == 0 {
		return tui.TableCell{}
	}
	return tui.TableCell{Text: parts.Plain(), Style: styleOf(theme, parts[0].Tone)}
}

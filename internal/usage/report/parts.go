// Package report prints everything ax usage shows when it is not the live
// dashboard: the card, the plans report, breakdown tables, setup status and
// the JSON document. All output goes through ui.Printer. The formatting
// helpers return Parts, text tagged with a Tone, so the dashboard can draw
// the same words in its own colours from the same code.
package report

import (
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
)

// Tone is the emphasis a piece of text asks for; each output chooses the
// colour, from one palette.
type Tone = ui.Tone

const (
	ToneNormal  = ui.ToneNormal
	ToneStrong  = ui.ToneStrong
	ToneDim     = ui.ToneDim
	ToneFaint   = ui.ToneFaint // quieter than dim: tracks, zero values and fine print
	ToneGood    = ui.ToneGood
	ToneWarn    = ui.ToneWarn
	ToneBad     = ui.ToneBad
	ToneAccent  = ui.ToneAccent
	ToneHeading = ui.ToneHeading
	ToneLabel   = ui.ToneLabel
)

// Part is a piece of text in one tone.
type Part = ui.Span

// Parts is a line of text in tones.
type Parts []Part

// Plain is the text without tones.
func (ps Parts) Plain() string {
	var out strings.Builder
	for _, part := range ps {
		out.WriteString(Clean(part.Text))
	}
	return out.String()
}

// Width is the number of terminal columns the text takes.
func (ps Parts) Width() int { return tui.TextWidth(ps.Plain()) }

// Paint renders the parts with the printer's colours; where colour is off it
// is the plain text.
func (ps Parts) Paint(p *ui.Printer) string {
	var out strings.Builder
	for _, part := range ps {
		out.WriteString(p.PaintTone(part.Tone, Clean(part.Text)))
	}
	return out.String()
}

// Cut returns the parts shortened to at most width columns, ending in the
// printer's ellipsis when something was cut.
func (ps Parts) Cut(width int, ellipsis string) Parts {
	if ps.Width() <= width {
		return ps
	}
	room := width - tui.TextWidth(ellipsis)
	var out Parts
	for _, part := range ps {
		w := tui.TextWidth(part.Text)
		if w <= room {
			out = append(out, part)
			room -= w
			continue
		}
		if room > 0 {
			out = append(out, Part{Text: tui.Truncate(part.Text, room, ""), Tone: part.Tone})
		}
		break
	}
	return append(out, Part{Text: ellipsis, Tone: ToneDim})
}

// P is a shorthand for building Parts from text in one tone.
func P(tone Tone, text string) Parts { return Parts{{Text: Clean(text), Tone: tone}} }

// join concatenates parts lists.
func join(lists ...Parts) Parts {
	var out Parts
	for _, list := range lists {
		out = append(out, list...)
	}
	return out
}

// Entry is a labelled line: a hero row, a plan row.
type Entry struct {
	Label Parts
	Value Parts
}

// Column is a table column title and alignment.
type Column struct {
	Title string
	Right bool
}

// Table is a titled grid of toned cells, shared by the printed reports and
// the dashboard.
type Table struct {
	Columns []Column
	Rows    [][]Parts
}

// glyphs is the glyph source for helpers that take a unicode flag.
func glyphs(unicode bool) tui.Theme { return tui.Theme{Unicode: unicode} }

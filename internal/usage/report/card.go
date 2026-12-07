package report

import (
	"strings"

	"agenttricks/internal/tui/logo"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

const (
	// cardHeight sizes the card's logo as a terminal this tall would.
	cardHeight = 40
	// cardMaxWidth is the widest the card is drawn.
	cardMaxWidth = 110
	// wideModels is the width from which the models table shows requests.
	wideModels = 96
	logoGap    = 5
	modelRows  = 6
)

// CardOptions say how Card is drawn.
type CardOptions struct {
	Logo  string // a logo.Choices value; "" is auto
	Width int    // columns available; 0 uses the printer's width
}

// Card prints the one-shot summary: the logo when there is room (88 columns
// or more), the headline numbers, the top models, each plan's limits, and
// the fine print.
func Card(p *ui.Printer, s usage.Snapshot, o CardOptions) {
	unicode := p.Caps().Unicode
	width := o.Width
	if width <= 0 {
		width = p.Caps().Width
	}
	inner := min(width-4, cardMaxWidth)
	p.Line("")
	writeLines(p, heroLines(p, s, o.Logo, inner))
	if len(s.Stats.Models) > 0 {
		p.Line("")
		writeLines(p, tableLines(p, ModelsTable(s.Stats, modelRows, inner >= wideModels, unicode), cardIndent))
	}
	plans := planLines(p, s, inner)
	if len(plans) > 0 {
		p.Line("")
		writeLines(p, plans)
	}
	if opaque := opaqueLines(p, s); len(opaque) > 0 {
		p.Line("")
		writeLines(p, opaque)
	}
	if notes := FooterNotes(s, unicode); len(s.Stats.Models) > 0 && len(notes) > 0 {
		p.Line("")
		writeLine(p, join(P(ToneNormal, strings.Repeat(" ", cardIndent)), joinNotes(notes, unicode)))
	}
}

func joinNotes(notes []Parts, unicode bool) Parts {
	var out Parts
	for i, note := range notes {
		if i > 0 {
			out = append(out, Part{Text: Dot(unicode), Tone: ToneFaint})
		}
		out = append(out, note...)
	}
	return out
}

// heroLines are the headline rows with the logo beside them when it fits.
func heroLines(p *ui.Printer, s usage.Snapshot, choice string, inner int) []Parts {
	name := logo.Resolve(choice, s.Stats.TopProvider())
	rows := 0
	if name != "" && p.Caps().Unicode { // the logo is drawn with block characters
		rows = logo.RowsFor(inner, cardHeight)
	}
	entries := HeroRows(s, p.Caps().Unicode)
	if rows == 0 {
		return entryLines(p, entries, heroLabelWidth, cardIndent, 0)
	}
	art := logo.Plain(name, rows)
	text := entryLines(p, entries, heroLabelWidth, 0, cardIndent+logo.Columns(rows)+logoGap)
	return sideBySide(art, text, cardIndent, logoGap)
}

// planLines are every plan's rows, one plan under another.
func planLines(p *ui.Printer, s usage.Snapshot, inner int) []Parts {
	var lines []Parts
	for i, plan := range s.Plans {
		if i > 0 {
			lines = append(lines, nil)
		}
		rows := PlanRows(plan, PlanOptions{Now: s.Now, BarWidth: max(min(inner-60, 30), 8), Detail: DetailFull, Unicode: p.Caps().Unicode})
		lines = append(lines, entryLines(p, rows, 12, cardIndent, 0)...)
	}
	return lines
}

// OpaqueEntries are the harnesses that run here but store no token counts
// ax could read, one line each.
func OpaqueEntries(s usage.Snapshot) []Entry {
	var rows []Entry
	for _, h := range s.Harnesses {
		if h.Opaque && (h.Installed || h.Files > 0) {
			rows = append(rows, Entry{Label: P(ToneDim, h.Name), Value: P(ToneDim, "stores no token counts on disk")})
		}
	}
	return rows
}

func opaqueLines(p *ui.Printer, s usage.Snapshot) []Parts {
	return entryLines(p, OpaqueEntries(s), 12, cardIndent, 0)
}

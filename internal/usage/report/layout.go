package report

import (
	"strings"

	"agenttricks/internal/ui"
)

const (
	columnGap  = 2
	labelGap   = 2
	cardIndent = 2
)

// room is how many columns a line may use after indent; unlimited when the
// output is not a terminal, so piped output is never cut.
func room(p *ui.Printer, indent int) int {
	if !p.Caps().Terminal {
		return 1 << 30
	}
	return max(p.Caps().Width-indent, 8)
}

// entryLines lays entries out as "label  value" lines with the labels
// aligned. reserve is how many columns something drawn beside the lines, such
// as a logo, already takes.
func entryLines(p *ui.Printer, entries []Entry, labelMin, indent, reserve int) []Parts {
	labelWidth := labelMin
	for _, e := range entries {
		labelWidth = max(labelWidth, e.Label.Width())
	}
	ellipsis := p.Glyph(ui.GlyphEllipsis)
	lines := make([]Parts, len(entries))
	for i, e := range entries {
		line := P(ToneNormal, strings.Repeat(" ", indent))
		if e.Value.Width() == 0 {
			lines[i] = join(line, e.Label)
			continue
		}
		line = join(line, e.Label, P(ToneNormal, strings.Repeat(" ", labelWidth-e.Label.Width()+labelGap)))
		lines[i] = join(line, e.Value.Cut(room(p, indent+reserve+labelWidth+labelGap), ellipsis))
	}
	return lines
}

// tableLines lays a table out with a dim header and the last column cut to
// the terminal's width.
func tableLines(p *ui.Printer, t Table, indent int) []Parts {
	widths := make([]int, len(t.Columns))
	for i, c := range t.Columns {
		widths[i] = len([]rune(c.Title))
	}
	for _, row := range t.Rows {
		for i := range t.Columns {
			if i < len(row) {
				widths[i] = max(widths[i], row[i].Width())
			}
		}
	}
	head := make([]Parts, len(t.Columns))
	for i, c := range t.Columns {
		head[i] = P(ToneDim, c.Title)
	}
	lines := make([]Parts, 0, len(t.Rows)+1)
	for _, row := range append([][]Parts{head}, t.Rows...) {
		lines = append(lines, tableLine(p, t.Columns, widths, row, indent))
	}
	return lines
}

func tableLine(p *ui.Printer, columns []Column, widths []int, row []Parts, indent int) Parts {
	line := P(ToneNormal, strings.Repeat(" ", indent))
	used := indent
	for i, column := range columns {
		var cell Parts
		if i < len(row) {
			cell = row[i]
		}
		last := i == len(columns)-1
		if last {
			cell = cell.Cut(room(p, used), p.Glyph(ui.GlyphEllipsis))
		}
		padding := strings.Repeat(" ", widths[i]-cell.Width())
		switch {
		case column.Right:
			line = append(line, P(ToneNormal, padding)...)
			line = append(line, cell...)
		case last:
			line = append(line, cell...)
		default:
			line = append(line, cell...)
			line = append(line, P(ToneNormal, padding)...)
		}
		if !last {
			line = append(line, P(ToneNormal, strings.Repeat(" ", columnGap))...)
		}
		used += widths[i] + columnGap
	}
	return trimLine(line)
}

func trimLine(line Parts) Parts {
	for i := len(line) - 1; i >= 0; i-- {
		line[i].Text = strings.TrimRight(line[i].Text, " ")
		if line[i].Text != "" {
			return line[:i+1]
		}
	}
	return nil
}

// writeLines prints each line.
func writeLines(p *ui.Printer, lines []Parts) {
	for _, line := range lines {
		writeLine(p, line)
	}
}

func writeLine(p *ui.Printer, line Parts) {
	cleaned := make(Parts, len(line))
	for i, part := range line {
		part.Text = Clean(part.Text)
		cleaned[i] = part
	}
	p.StyledLine(cleaned...)
}

// sideBySide puts art on the left and text lines on the right, both centred
// vertically against each other, with gap blank columns between.
func sideBySide(art []string, text []Parts, indent, gap int) []Parts {
	artWidth := 0
	for _, line := range art {
		artWidth = max(artWidth, len([]rune(line)))
	}
	height := max(len(art), len(text))
	artTop, textTop := (height-len(art))/2, (height-len(text))/2
	lines := make([]Parts, height)
	for i := range lines {
		left := strings.Repeat(" ", artWidth)
		if j := i - artTop; j >= 0 && j < len(art) {
			left = art[j] + strings.Repeat(" ", artWidth-len([]rune(art[j])))
		}
		var right Parts
		if j := i - textTop; j >= 0 && j < len(text) {
			right = text[j]
		}
		lines[i] = trimLine(join(P(ToneNormal, strings.Repeat(" ", indent)+left+strings.Repeat(" ", gap)), right))
	}
	return lines
}

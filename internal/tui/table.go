package tui

// Column describes one table column.
type Column struct {
	Title    string
	Align    Align
	Flex     bool // takes the spare width and gives it up first; the first column when none is marked
	MinWidth int  // the narrowest a flexible column may get; 8 when zero
}

// TableCell is one cell of text.
type TableCell struct {
	Text  string
	Style Style // the zero Style uses the theme's text style
}

// Table is a header row over scrolling data rows with an optional selected
// row. Draw keeps Selected in view, so callers only move Selected.
type Table struct {
	Columns  []Column
	Rows     [][]TableCell
	Selected int // the highlighted row; -1 for none

	offset int
	page   int
}

const (
	columnGap      = 2
	defaultMinFlex = 8
)

// Handle moves the selection with up, down, page up, page down, home and end
// and reports whether the key was one of those.
func (t *Table) Handle(key Key) bool {
	last := len(t.Rows) - 1
	switch key.Code {
	case KeyUp:
		t.Selected--
	case KeyDown:
		t.Selected++
	case KeyPageUp:
		t.Selected -= max(t.page, 1)
	case KeyPageDown:
		t.Selected += max(t.page, 1)
	case KeyHome:
		t.Selected = 0
	case KeyEnd:
		t.Selected = last
	default:
		return false
	}
	t.Selected = min(max(t.Selected, 0), max(last, 0))
	return true
}

// VisibleRows is how many data rows fit in a region of the given height.
func VisibleRows(height int) int { return max(height-1, 0) }

// Draw shows the table in the region.
func (t *Table) Draw(b *Buffer, r Rect, theme Theme) {
	if r.Empty() || len(t.Columns) == 0 {
		return
	}
	visible := VisibleRows(r.H)
	t.page = max(visible, 1)
	t.offset = scrollTo(t.offset, t.Selected, visible, len(t.Rows))
	scrolls := len(t.Rows) > visible
	width := r.W
	if scrolls {
		width--
	}
	widths := columnWidths(t.Columns, t.Rows, width)
	t.drawRow(b, r.Row(0), widths, headerCells(t.Columns, widths), theme.Header, theme)
	for i := 0; i < visible && t.offset+i < len(t.Rows); i++ {
		line := r.Row(1 + i)
		t.drawRow(b, line, widths, t.Rows[t.offset+i], theme.Text, theme)
		if t.offset+i == t.Selected {
			b.AddAttrs(Rect{X: line.X, Y: line.Y, W: width, H: 1}, AttrReverse)
		}
	}
	if scrolls {
		drawScrollbar(b, Rect{X: r.X + r.W - 1, Y: r.Y + 1, W: 1, H: visible}, t.offset, visible, len(t.Rows), theme)
	}
}

func headerCells(columns []Column, widths []int) []TableCell {
	cells := make([]TableCell, len(widths))
	for i := range cells {
		cells[i].Text = columns[i].Title
	}
	return cells
}

func (t *Table) drawRow(b *Buffer, line Rect, widths []int, cells []TableCell, base Style, theme Theme) {
	x := line.X
	for i, width := range widths {
		cell := TableCell{}
		if i < len(cells) {
			cell = cells[i]
		}
		style := cell.Style
		if style == (Style{}) {
			style = base
		}
		text := Pad(Fold(theme, cell.Text), width, t.Columns[i].Align, theme.Glyph(GlyphEllipsis))
		b.Text(line, x, line.Y, text, style)
		x += width + columnGap
	}
}

// drawScrollbar draws a rail with a handle showing where the visible rows sit
// among all rows.
func drawScrollbar(b *Buffer, r Rect, offset, visible, total int, theme Theme) {
	thumb := max(r.H*visible/total, 1)
	top := 0
	if total > visible {
		top = offset * (r.H - thumb) / (total - visible)
	}
	for y := 0; y < r.H; y++ {
		if y >= top && y < top+thumb {
			b.Text(r, r.X, r.Y+y, theme.Glyph(GlyphThumb), theme.Dim)
		} else {
			b.Text(r, r.X, r.Y+y, theme.Glyph(GlyphTrack), theme.Faint)
		}
	}
}

// columnWidths fits the columns to the available width. Each column is as wide
// as its widest cell; the flexible column takes spare room, or gives some up
// down to its minimum, and when that is not enough trailing columns are
// dropped, so the result may have fewer entries than there are columns.
func columnWidths(columns []Column, rows [][]TableCell, available int) []int {
	widths := make([]int, len(columns))
	for i, column := range columns {
		widths[i] = TextWidth(column.Title)
		for _, row := range rows {
			if i < len(row) {
				widths[i] = max(widths[i], TextWidth(row[i].Text))
			}
		}
	}
	flex := flexColumn(columns)
	for {
		total := columnGap * (len(widths) - 1)
		for _, w := range widths {
			total += w
		}
		switch excess := total - available; {
		case excess <= 0:
			if flex < len(widths) {
				widths[flex] -= excess
			}
			return widths
		case flex < len(widths) && widths[flex]-excess >= minFlex(columns[flex]):
			widths[flex] -= excess
			return widths
		case len(widths) == 1:
			widths[0] = max(available, 0)
			return widths
		}
		widths = widths[:len(widths)-1]
	}
}

func flexColumn(columns []Column) int {
	for i, column := range columns {
		if column.Flex {
			return i
		}
	}
	return 0
}

func minFlex(column Column) int {
	if column.MinWidth > 0 {
		return column.MinWidth
	}
	return defaultMinFlex
}

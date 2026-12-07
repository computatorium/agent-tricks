package tui

import "unicode"

// DrawTabs draws a strip of labels on the region's first row with one
// selected. It returns the columns used. Labels that do not fit are cut off
// at the region's edge.
func DrawTabs(b *Buffer, r Rect, labels []string, selected int, theme Theme) int {
	x := r.X
	for i, label := range labels {
		style := theme.Dim
		if i == selected {
			style = theme.Accent.With(AttrBold | AttrReverse)
		}
		x += b.Text(r, x, r.Y, " "+label+" ", style)
		x += b.Text(r, x, r.Y, " ", Style{})
	}
	return x - r.X
}

// Tab is a label and the key that goes to it.
type Tab struct {
	Label string
	Key   rune
}

// tabForm is how much of the strip is spelled out; the strip takes the
// fullest form that fits, so a narrow terminal keeps every tab reachable.
type tabForm int

const (
	tabsFull     tabForm = iota // every label
	tabsSelected                // the selected label, the others as their keys
	tabsKeys                    // the selected label, the others as bare keys
	tabsAllKeys                 // every tab as its key, the selected one padded
	tabsOne                     // the selected label alone
)

// tabCell is one tab as drawn: its text split around the key.
type tabCell struct {
	before, key, after string
	selected           bool
}

func (c tabCell) width() int { return TextWidth(c.before + c.key + c.after) }

// DrawKeyedTabs draws the strip like DrawTabs and underlines each tab's key
// in its label; a key the label does not contain follows it in brackets. When
// the labels do not fit, the unselected ones shrink to their keys, and
// finally only the selected tab is shown, so the strip never overflows. It
// returns the columns used.
func DrawKeyedTabs(b *Buffer, r Rect, tabs []Tab, selected int, theme Theme) int {
	var cells []tabCell
	for form := tabsFull; form <= tabsOne; form++ {
		cells = tabCells(tabs, selected, form)
		if stripWidth(cells) <= r.W {
			break
		}
	}
	x := r.X
	for i, c := range cells {
		style := theme.Dim
		if c.selected {
			style = theme.Accent.With(AttrBold | AttrReverse)
		}
		x += b.Text(r, x, r.Y, c.before, style)
		x += b.Text(r, x, r.Y, c.key, style.With(AttrUnderline))
		x += b.Text(r, x, r.Y, c.after, style)
		if i < len(cells)-1 {
			x += b.Text(r, x, r.Y, " ", Style{})
		}
	}
	return x - r.X
}

func stripWidth(cells []tabCell) int {
	total := max(len(cells)-1, 0)
	for _, c := range cells {
		total += c.width()
	}
	return total
}

// tabCells lays the tabs out in a form.
func tabCells(tabs []Tab, selected int, form tabForm) []tabCell {
	var cells []tabCell
	for i, tab := range tabs {
		switch {
		case form == tabsOne && i != selected:
			continue
		case form == tabsAllKeys || (i != selected && form != tabsFull):
			pad := " "
			if form != tabsSelected && i != selected {
				pad = ""
			}
			cells = append(cells, tabCell{before: pad, key: string(tab.Key), after: pad, selected: i == selected})
		default:
			cell := keyedCell(tab)
			cell.before, cell.after, cell.selected = " "+cell.before, cell.after+" ", i == selected
			cells = append(cells, cell)
		}
	}
	return cells
}

// keyedCell splits a label around its key; a label without the key gets it
// in brackets at the end.
func keyedCell(tab Tab) tabCell {
	runes := []rune(tab.Label)
	for i, r := range runes {
		if unicode.ToLower(r) == unicode.ToLower(tab.Key) {
			return tabCell{before: string(runes[:i]), key: string(r), after: string(runes[i+1:])}
		}
	}
	return tabCell{before: tab.Label + "(", key: string(tab.Key), after: ")"}
}

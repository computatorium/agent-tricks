package tui

// PickList is a vertical list of choices with one selected, for settings that
// take one of a few values.
type PickList struct {
	Items    []string
	Labels   []string // optional text to show for each item, when it differs from the value
	Selected int

	offset int
	page   int
}

// Value is the selected item, or "" for an empty list.
func (p *PickList) Value() string {
	if p.Selected < 0 || p.Selected >= len(p.Items) {
		return ""
	}
	return p.Items[p.Selected]
}

// Select selects the item equal to value and reports whether there was one.
func (p *PickList) Select(value string) bool {
	for i, item := range p.Items {
		if item == value {
			p.Selected = i
			return true
		}
	}
	return false
}

// Handle moves the selection with up, down, page up, page down, home and end
// and reports whether the key was one of those.
func (p *PickList) Handle(key Key) bool {
	last := len(p.Items) - 1
	switch key.Code {
	case KeyUp:
		p.Selected--
	case KeyDown:
		p.Selected++
	case KeyPageUp:
		p.Selected -= max(p.page, 1)
	case KeyPageDown:
		p.Selected += max(p.page, 1)
	case KeyHome:
		p.Selected = 0
	case KeyEnd:
		p.Selected = last
	default:
		return false
	}
	p.Selected = min(max(p.Selected, 0), max(last, 0))
	return true
}

// Draw shows the items, one per row, scrolled so the selection is visible.
func (p *PickList) Draw(b *Buffer, r Rect, theme Theme) {
	if r.Empty() {
		return
	}
	p.page = r.H
	p.offset = scrollTo(p.offset, p.Selected, r.H, len(p.Items))
	for row := 0; row < r.H && p.offset+row < len(p.Items); row++ {
		line := r.Row(row)
		item := p.Items[p.offset+row]
		if i := p.offset + row; i < len(p.Labels) && p.Labels[i] != "" {
			item = p.Labels[i]
		}
		if p.offset+row == p.Selected {
			DrawText(b, line, theme.Glyph(GlyphMarker)+" "+item, theme.Accent.With(AttrBold), AlignLeft, theme)
			continue
		}
		DrawText(b, line, "  "+item, theme.Text, AlignLeft, theme)
	}
}

// scrollTo returns the first visible row so that selected is visible in a
// window of height rows over total rows, moving as little as possible.
func scrollTo(offset, selected, height, total int) int {
	if selected >= 0 {
		offset = min(offset, selected)
		offset = max(offset, selected-height+1)
	}
	return min(max(offset, 0), max(total-height, 0))
}

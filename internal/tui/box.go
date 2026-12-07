package tui

import "strings"

// DrawBox draws a border around the region with an optional title in the top
// edge, clears the inside and returns the inner region.
func DrawBox(b *Buffer, r Rect, title string, border Style, theme Theme) Rect {
	if r.W < 2 || r.H < 2 {
		return Rect{}
	}
	b.Fill(r, ' ', Style{})
	horizontal := theme.Glyph(GlyphHorizontal)
	b.Text(r, r.X, r.Y, theme.Glyph(GlyphCornerTopLeft)+strings.Repeat(horizontal, r.W-2)+theme.Glyph(GlyphCornerTopRight), border)
	b.Text(r, r.X, r.Y+r.H-1, theme.Glyph(GlyphCornerBottomLeft)+strings.Repeat(horizontal, r.W-2)+theme.Glyph(GlyphCornerBottomRight), border)
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		b.Text(r, r.X, y, theme.Glyph(GlyphVertical), border)
		b.Text(r, r.X+r.W-1, y, theme.Glyph(GlyphVertical), border)
	}
	if title != "" && r.W > 6 {
		label := " " + Truncate(title, r.W-6, theme.Glyph(GlyphEllipsis)) + " "
		b.Text(r, r.X+2, r.Y, label, border.With(AttrBold))
	}
	return r.Inset(1)
}

// Centered returns a region of the given size in the middle of outer, shrunk
// to fit when outer is smaller.
func Centered(outer Rect, w, h int) Rect {
	w, h = min(w, outer.W), min(h, outer.H)
	return Rect{X: outer.X + (outer.W-w)/2, Y: outer.Y + (outer.H-h)/2, W: w, H: h}
}

// DrawOverlay draws a bordered box of the given size over the middle of
// outer and returns its inner region.
func DrawOverlay(b *Buffer, outer Rect, w, h int, title string, theme Theme) Rect {
	return DrawBox(b, Centered(outer, w, h), title, theme.BorderStyle, theme)
}

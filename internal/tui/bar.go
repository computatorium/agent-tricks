package tui

import (
	"math"
	"strings"
)

// BarFill is how many of width cells a bar showing frac fills: any share above
// zero fills at least one cell so that small values stay visible.
func BarFill(frac float64, width int) int {
	if math.IsNaN(frac) || width <= 0 {
		return 0
	}
	fill := int(math.Round(frac * float64(width)))
	if frac > 0 {
		fill = max(fill, 1)
	}
	return min(max(fill, 0), width)
}

// DrawBar draws a horizontal bar filling frac of the region's first row.
func DrawBar(b *Buffer, r Rect, frac float64, fill Style, theme Theme) {
	if r.Empty() {
		return
	}
	k := BarFill(frac, r.W)
	b.Text(r, r.X, r.Y, strings.Repeat(theme.Glyph(GlyphBarFill), k), fill)
	b.Text(r, r.X+k, r.Y, strings.Repeat(theme.Glyph(GlyphBarTrack), r.W-k), theme.Track)
}

// SparkLevels maps values to sparkline heights 0 to 7, scaled to the largest
// value or to top if that is larger. A value of zero or less, or any value
// when nothing is positive, is -1; a NaN, standing for a value that is not
// known, is -2.
func SparkLevels(values []float64, top float64) []int {
	high := top
	for _, v := range values {
		if !math.IsNaN(v) {
			high = max(high, v)
		}
	}
	levels := make([]int, len(values))
	for i, v := range values {
		switch {
		case math.IsNaN(v):
			levels[i] = -2
		case v <= 0 || high <= 0:
			levels[i] = -1
		default:
			levels[i] = min(int(v/high*7+0.5), 7)
		}
	}
	return levels
}

// SparkString is the sparkline as text in the theme's glyphs.
func SparkString(values []float64, top float64, theme Theme) string {
	var out strings.Builder
	for _, level := range SparkLevels(values, top) {
		switch level {
		case -2:
			out.WriteString(theme.Glyph(GlyphSparkUnknown))
		case -1:
			out.WriteString(theme.Glyph(GlyphSparkZero))
		default:
			out.WriteString(theme.SparkLevel(level))
		}
	}
	return out.String()
}

// DrawSparkline draws one character per value on the region's first row,
// keeping the newest values when there are more than fit. Zeros and unknown
// values are drawn faint.
func DrawSparkline(b *Buffer, r Rect, values []float64, style Style, top float64, theme Theme) {
	if r.Empty() {
		return
	}
	if len(values) > r.W {
		values = values[len(values)-r.W:]
	}
	for i, level := range SparkLevels(values, top) {
		cellStyle, glyph := style, ""
		switch level {
		case -2:
			cellStyle, glyph = theme.Faint, theme.Glyph(GlyphSparkUnknown)
		case -1:
			cellStyle, glyph = theme.Faint, theme.Glyph(GlyphSparkZero)
		default:
			glyph = theme.SparkLevel(level)
		}
		b.Text(r, r.X+i, r.Y, glyph, cellStyle)
	}
}

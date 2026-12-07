package tui

import "agenttricks/internal/ui"

// Glyph is a symbol every widget draws; each has an ASCII fallback.
type Glyph int

const (
	GlyphBarFill Glyph = iota
	GlyphBarTrack
	GlyphSparkZero    // a period of no activity
	GlyphSparkUnknown // a value that is not known
	GlyphEllipsis
	GlyphHorizontal
	GlyphVertical
	GlyphCornerTopLeft
	GlyphCornerTopRight
	GlyphCornerBottomLeft
	GlyphCornerBottomRight
	GlyphMarker // the selected row
	GlyphUp
	GlyphDown
	GlyphDot
	GlyphRing
	GlyphThumb // the scroll bar's handle
	GlyphTrack // the scroll bar's rail
	GlyphArrow
	GlyphCursor
)

var glyphForms = [...][2]string{
	GlyphBarFill: {"━", "="}, GlyphBarTrack: {"━", "-"}, GlyphSparkZero: {"▁", "_"}, GlyphSparkUnknown: {"·", "."},
	GlyphEllipsis: {"…", "..."}, GlyphHorizontal: {"─", "-"}, GlyphVertical: {"│", "|"},
	GlyphCornerTopLeft: {"╭", "+"}, GlyphCornerTopRight: {"╮", "+"},
	GlyphCornerBottomLeft: {"╰", "+"}, GlyphCornerBottomRight: {"╯", "+"},
	GlyphMarker: {"▸", ">"}, GlyphUp: {"▲", "^"}, GlyphDown: {"▼", "v"}, GlyphDot: {"●", "*"},
	GlyphRing: {"○", "o"}, GlyphThumb: {"┃", "#"}, GlyphTrack: {"│", "|"}, GlyphArrow: {"→", "->"},
	GlyphCursor: {"▏", "|"},
}

// sparkLevels are the eight heights of a sparkline.
var sparkLevels = [2][8]string{
	{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"},
	{".", ":", "-", "=", "+", "*", "#", "%"},
}

// Theme carries what widgets need to look right on this terminal: the colour
// depth, whether Unicode glyphs are safe, and the palette.
type Theme struct {
	Depth   Depth
	Unicode bool

	Text, Dim, Faint, Track        Style
	Accent, Good, Warn, Bad        Style
	Header, Selection, BorderStyle Style
}

// NewTheme builds the theme for a terminal with these capabilities.
func NewTheme(caps ui.Caps, getenv func(string) string) Theme {
	theme := defaultTheme()
	theme.Depth = DetectDepth(caps, getenv)
	theme.Unicode = caps.Unicode
	return theme.withTones()
}

// DefaultTheme is a Unicode, true-colour theme, for tests and fakes.
func DefaultTheme() Theme {
	theme := defaultTheme()
	theme.Unicode = true
	return theme
}

func defaultTheme() Theme {
	theme := Theme{
		Text:        Style{},
		Track:       Style{FG: RGB(58, 58, 58)},
		Header:      Style{FG: RGB(128, 128, 128), Attrs: AttrBold},
		Selection:   Style{Attrs: AttrReverse},
		BorderStyle: Style{FG: RGB(100, 100, 100)},
	}
	theme.Depth = DepthTrueColor
	return theme.withTones()
}

// withTones sets the tone fields from the shared palette at the theme's own
// depth, so the dash and the command line agree and no colour is drawn where
// the terminal has none.
func (t Theme) withTones() Theme {
	t.Dim, t.Faint = t.Tone(ui.ToneDim), t.Tone(ui.ToneFaint)
	t.Accent, t.Good = t.Tone(ui.ToneAccent), t.Tone(ui.ToneGood)
	t.Warn, t.Bad = t.Tone(ui.ToneWarn), t.Tone(ui.ToneBad)
	return t
}

// Tone is the style of a tone at this theme's colour depth: the one mapping
// from tone to style.
func (t Theme) Tone(tone ui.Tone) Style {
	look := ui.LookOf(tone, t.Depth)
	return Style{FG: look.Color, Attrs: look.Attrs}
}

// Glyph returns the symbol, or its ASCII form when Unicode is off.
func (t Theme) Glyph(g Glyph) string {
	if t.Unicode {
		return glyphForms[g][0]
	}
	return glyphForms[g][1]
}

// SparkLevel is the sparkline character for level 0 (lowest) to 7.
func (t Theme) SparkLevel(level int) string {
	index := 1
	if t.Unicode {
		index = 0
	}
	return sparkLevels[index][min(max(level, 0), 7)]
}

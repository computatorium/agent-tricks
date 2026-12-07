package tui

import (
	"strings"

	"agenttricks/internal/ui"
)

// Depth is how many colours the terminal can show.
type Depth = ui.Depth

const (
	DepthNone      = ui.DepthNone      // attributes only
	Depth16        = ui.Depth16        // the sixteen ANSI colours
	Depth256       = ui.Depth256       // the 256-colour palette
	DepthTrueColor = ui.DepthTrueColor // 24-bit colour
)

// DetectDepth picks the colour depth from the capabilities and the
// environment; see ui.DepthOf.
func DetectDepth(caps ui.Caps, getenv func(string) string) Depth {
	return ui.DepthOf(caps.Color, getenv)
}

// Color is a 24-bit colour. The zero Color is the terminal's own default.
type Color = ui.Color

// RGB returns a set colour.
func RGB(r, g, b uint8) Color { return ui.RGB(r, g, b) }

// Hex parses "#rrggbb"; text that is not a colour gives the default colour.
func Hex(text string) Color { return ui.Hex(text) }

// Attr is a set of text attributes.
type Attr = ui.Attr

const (
	AttrBold      = ui.AttrBold
	AttrDim       = ui.AttrDim
	AttrUnderline = ui.AttrUnderline
	AttrReverse   = ui.AttrReverse
	AttrItalic    = ui.AttrItalic
)

// Style is how a cell looks. It is comparable, so equal styles can be merged.
type Style struct {
	FG, BG Color
	Attrs  Attr
}

// Fg returns s with a foreground colour.
func (s Style) Fg(c Color) Style { s.FG = c; return s }

// Bg returns s with a background colour.
func (s Style) Bg(c Color) Style { s.BG = c; return s }

// With returns s with attributes added.
func (s Style) With(a Attr) Style { s.Attrs |= a; return s }

// sgr is the escape sequence that sets exactly this style from a clean state.
func (s Style) sgr(depth Depth) string {
	codes := append([]string{"0"}, s.Attrs.Codes()...)
	codes = append(codes, s.FG.Codes(depth, false)...)
	codes = append(codes, s.BG.Codes(depth, true)...)
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

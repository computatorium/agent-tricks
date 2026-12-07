package ui

import "strings"

// Tone is the emphasis a piece of text asks for. Each output chooses how to
// show it, but the palette is one: LookOf.
type Tone int

const (
	ToneNormal Tone = iota
	ToneStrong
	ToneDim
	ToneFaint // quieter than dim: tracks, zero values and fine print
	ToneGood
	ToneWarn
	ToneBad
	ToneAccent  // something to type or press
	ToneHeading // a section title
	ToneLabel   // a table header or field name
)

// Attr is a set of text attributes.
type Attr uint8

const (
	AttrBold Attr = 1 << iota
	AttrDim
	AttrUnderline
	AttrReverse
	AttrItalic
)

// attrCodes lists the SGR code of each attribute in emission order.
var attrCodes = []struct {
	flag Attr
	code string
}{{AttrBold, "1"}, {AttrDim, "2"}, {AttrItalic, "3"}, {AttrUnderline, "4"}, {AttrReverse, "7"}}

// Codes are the SGR parameters of the attributes.
func (a Attr) Codes() []string {
	var codes []string
	for _, attr := range attrCodes {
		if a&attr.flag != 0 {
			codes = append(codes, attr.code)
		}
	}
	return codes
}

// Look is how a tone is drawn: a colour and attributes.
type Look struct {
	Color Color
	Attrs Attr
}

// SGR is the escape sequence that sets exactly this look from a clean state.
func (l Look) SGR(depth Depth) string {
	codes := append([]string{"0"}, l.Attrs.Codes()...)
	codes = append(codes, l.Color.Codes(depth, false)...)
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

func grey(v uint8) Color { return RGB(v, v, v) }

// LookOf is the one place that says what a tone looks like at a colour depth.
// With colour, tones differ by hue and a few weights. Without it, attributes
// keep them apart: bold for strong text, underline for warnings, bold and
// underline for failures, dim for quiet text.
func LookOf(tone Tone, depth Depth) Look {
	colour := depth != DepthNone
	switch tone {
	case ToneStrong, ToneHeading:
		return Look{Attrs: AttrBold}
	case ToneLabel:
		if !colour || depth == Depth16 {
			return Look{Attrs: AttrBold | AttrDim}
		}
		return Look{Color: grey(128), Attrs: AttrBold}
	case ToneDim:
		return dimLook(depth)
	case ToneFaint:
		return faintLook(depth)
	case ToneGood:
		return coloured(hue(Hex("#9ece6a"), 2, depth), 0, depth)
	case ToneWarn:
		return coloured(hue(Hex("#e0af68"), 3, depth), AttrUnderline, depth)
	case ToneBad:
		return coloured(hue(Hex("#f7768e"), 9, depth), AttrBold|AttrUnderline, depth)
	case ToneAccent:
		return coloured(hue(Hex("#b4a7ff"), 14, depth), AttrBold, depth)
	}
	return Look{}
}

// hue is the palette colour, or at sixteen colours the ANSI colour that keeps
// the hue: nearest-colour matching turns the green into yellow there. The
// plain colours are used, not the bright ones, because themes such as
// Solarized map the bright set to background greys.
func hue(c Color, ansi int, depth Depth) Color {
	if depth == Depth16 {
		return ansi16[ansi]
	}
	return c
}

// coloured is the colour where there is one and the attributes where not.
func coloured(c Color, attrs Attr, depth Depth) Look {
	if depth == DepthNone {
		return Look{Attrs: attrs}
	}
	return Look{Color: c}
}

// dimLook is grey where the terminal can show it. The sixteen colours leave
// the colour alone and dim it: bright black vanishes on some themes.
func dimLook(depth Depth) Look {
	if depth == DepthNone || depth == Depth16 {
		return Look{Attrs: AttrDim}
	}
	return Look{Color: grey(128)}
}

// faintLook is quieter than dim. Italic marks it at true colour, where every
// terminal that matters has it; the sixteen colours cannot tell grey 68 from
// grey 128, so dim does.
func faintLook(depth Depth) Look {
	switch depth {
	case DepthNone:
		return Look{Attrs: AttrDim}
	case DepthTrueColor:
		return Look{Color: grey(68), Attrs: AttrItalic}
	case Depth16:
		return Look{Color: grey(68), Attrs: AttrDim}
	}
	return Look{Color: grey(68)}
}

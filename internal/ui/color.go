package ui

import (
	"strconv"
	"strings"
)

// Depth is how many colours the terminal can show.
type Depth int

const (
	DepthNone      Depth = iota // attributes only
	Depth16                     // the sixteen ANSI colours
	Depth256                    // the 256-colour palette
	DepthTrueColor              // 24-bit colour
)

// DepthOf picks the colour depth: NO_COLOR and TERM=dumb give none,
// COLORTERM=truecolor or 24bit gives true colour, a TERM naming 256color gives
// 256, anything else 16. color says whether the writer shows colour at all.
func DepthOf(color bool, getenv func(string) string) Depth {
	term := getenv("TERM")
	if !color || getenv("NO_COLOR") != "" || term == "dumb" {
		return DepthNone
	}
	switch strings.ToLower(getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return DepthTrueColor
	}
	if strings.Contains(term, "256color") {
		return Depth256
	}
	if strings.Contains(term, "direct") {
		return DepthTrueColor
	}
	return Depth16
}

// Color is a 24-bit colour. The zero Color is the terminal's own default.
type Color struct {
	R, G, B uint8
	Set     bool
}

// RGB returns a set colour.
func RGB(r, g, b uint8) Color { return Color{R: r, G: g, B: b, Set: true} }

// Hex parses "#rrggbb"; text that is not a colour gives the default colour.
func Hex(text string) Color {
	text = strings.TrimPrefix(text, "#")
	value, err := strconv.ParseUint(text, 16, 32)
	if err != nil || len(text) != 6 {
		return Color{}
	}
	return RGB(uint8(value>>16), uint8(value>>8), uint8(value))
}

// String is the colour as "#rrggbb", or "" for the default colour.
func (c Color) String() string {
	if !c.Set {
		return ""
	}
	const digits = "0123456789abcdef"
	out := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, v := range [3]uint8{c.R, c.G, c.B} {
		out[1+2*i], out[2+2*i] = digits[v>>4], digits[v&15]
	}
	return string(out)
}

// Blend moves c toward other by t, clamped to 0..1. A default colour is
// returned unchanged because there is nothing to blend.
func (c Color) Blend(other Color, t float64) Color {
	if !c.Set || !other.Set {
		return c
	}
	t = min(max(t, 0), 1)
	mix := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5) }
	return RGB(mix(c.R, other.R), mix(c.G, other.G), mix(c.B, other.B))
}

// Codes are the SGR parameters that set c as the foreground or background at
// the depth; none for the default colour or when the depth has no colour.
func (c Color) Codes(depth Depth, background bool) []string {
	if !c.Set || depth == DepthNone {
		return nil
	}
	base := 38
	if background {
		base = 48
	}
	switch depth {
	case DepthTrueColor:
		return []string{strconv.Itoa(base), "2", strconv.Itoa(int(c.R)), strconv.Itoa(int(c.G)), strconv.Itoa(int(c.B))}
	case Depth256:
		return []string{strconv.Itoa(base), "5", strconv.Itoa(c.Nearest256())}
	}
	index := c.Nearest16()
	code := 30 + index
	if index >= 8 {
		code = 90 + index - 8
	}
	if background {
		code += 10
	}
	return []string{strconv.Itoa(code)}
}

// cubeLevels are the intensities of the 6x6x6 colour cube's axes.
var cubeLevels = [6]int{0, 95, 135, 175, 215, 255}

// Nearest256 maps to the 6x6x6 colour cube or the grey ramp, whichever is closer.
func (c Color) Nearest256() int {
	level := func(v uint8) int {
		best := 0
		for i, l := range cubeLevels {
			if abs(l-int(v)) < abs(cubeLevels[best]-int(v)) {
				best = i
			}
		}
		return best
	}
	r, g, b := level(c.R), level(c.G), level(c.B)
	cube := RGB(uint8(cubeLevels[r]), uint8(cubeLevels[g]), uint8(cubeLevels[b]))
	grey := min(max((int(c.R)+int(c.G)+int(c.B))/3-3, 0)/10, 23)
	greyValue := uint8(8 + 10*grey)
	if distance(c, RGB(greyValue, greyValue, greyValue)) < distance(c, cube) {
		return 232 + grey
	}
	return 16 + 36*r + 6*g + b
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

var ansi16 = [16]Color{
	RGB(0, 0, 0), RGB(205, 49, 49), RGB(13, 188, 121), RGB(229, 229, 16),
	RGB(36, 114, 200), RGB(188, 63, 188), RGB(17, 168, 205), RGB(229, 229, 229),
	RGB(102, 102, 102), RGB(241, 76, 76), RGB(35, 209, 139), RGB(245, 245, 67),
	RGB(59, 142, 234), RGB(214, 112, 214), RGB(41, 184, 219), RGB(255, 255, 255),
}

// Nearest16 is the index of the closest of the sixteen ANSI colours.
func (c Color) Nearest16() int {
	best, bestDistance := 0, int(^uint(0)>>1)
	for i, candidate := range ansi16 {
		if d := distance(c, candidate); d < bestDistance {
			best, bestDistance = i, d
		}
	}
	return best
}

func distance(a, b Color) int {
	dr, dg, db := int(a.R)-int(b.R), int(a.G)-int(b.G), int(a.B)-int(b.B)
	return dr*dr + dg*dg + db*db
}

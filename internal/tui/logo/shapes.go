package logo

import (
	"math"

	"agenttricks/internal/tui"
)

// Every shape says whether a point is inside it. The canvas spans x in
// [-aspect, aspect] and y in [-1, 1], with y growing downward, so one
// definition serves every size.

func hypot(x, y float64) float64 { return math.Hypot(x, y) }

func radians(degrees float64) float64 { return degrees * math.Pi / 180 }

// stroke is inside a round-ended line from (x1, y1) to (x2, y2).
func stroke(x, y, x1, y1, x2, y2, half float64) bool {
	dx, dy := x2-x1, y2-y1
	t := math.Max(0, math.Min(1, ((x-x1)*dx+(y-y1)*dy)/(dx*dx+dy*dy)))
	return hypot(x-x1-t*dx, y-y1-t*dy) <= half
}

// slant is inside a flat-ended bar leaning from x=top at y=-0.9 to x=bottom at y=0.9.
func slant(x, y, top, bottom, half float64) bool {
	return math.Abs(y) <= 0.9 && math.Abs(x-(top+(bottom-top)*(y+0.9)/1.8)) <= half
}

// angle is in degrees counter-clockwise from the positive x axis, as seen on screen.
func angle(x, y float64) float64 {
	degrees := math.Atan2(-y, x) * 180 / math.Pi
	if degrees < 0 {
		degrees += 360
	}
	return degrees
}

// star is inside a four-pointed star.
func star(x, y, cx, cy, size float64) bool {
	return math.Pow(math.Abs(x-cx), 0.62)+math.Pow(math.Abs(y-cy), 0.62) <= math.Pow(size, 0.62)
}

func anthropic(x, y float64) bool {
	if slant(x, y, -0.36, -0.98, 0.15) || slant(x, y, -0.36, 0.26, 0.15) || slant(x, y, 0.4, 1.02, 0.15) {
		return true
	}
	return y >= 0.22 && y <= 0.5 && math.Abs(x+0.36) <= 0.45
}

func claude(x, y float64) bool {
	y -= 0.09 // the burst reaches 1.0 up but 0.82 down; shift it down to centre it
	r := hypot(x, y)
	if r < 0.16 {
		return true
	}
	a := radians(angle(x, y))
	for k := 0; k < 10; k++ {
		spoke := radians(float64(90 + 36*k))
		length := 1.0
		if k%2 == 1 {
			length = 0.82
		}
		if r <= length && math.Cos(a-spoke) > 0 && math.Abs(math.Sin(a-spoke))*r < 0.09*(1-0.3*r/length) {
			return true
		}
	}
	return false
}

func openai(x, y float64) bool {
	// Three interlocked capsule outlines.
	for k := 0; k < 3; k++ {
		ux, uy := math.Cos(radians(float64(60*k+30))), math.Sin(radians(float64(60*k+30)))
		along, across := x*ux+y*uy, -x*uy+y*ux
		if math.Abs(hypot(math.Max(math.Abs(along)-0.52, 0), across)-0.4) <= 0.07 {
			return true
		}
	}
	return false
}

func codex(x, y float64) bool {
	ax, ay := math.Abs(x)-0.92, math.Abs(y)-0.7
	edge := hypot(math.Max(ax, 0), math.Max(ay, 0)) + math.Min(math.Max(ax, ay), 0) // signed distance from a rectangle
	// A band just outside the rectangle is its outline, with rounded corners.
	if math.Abs(edge-0.1) <= 0.09 {
		return true
	}
	if stroke(x, y, -0.6, -0.36, -0.2, 0, 0.085) || stroke(x, y, -0.2, 0, -0.6, 0.36, 0.085) {
		return true
	}
	return stroke(x, y, 0.08, 0.38, 0.6, 0.38, 0.075)
}

func google(x, y float64) bool {
	r, a := hypot(x, y), angle(x, y)
	if r >= 0.58 && r <= 1.0 && !(a > 0 && a < 42) && a < 358 {
		return true
	}
	return x >= 0 && r <= 1.0 && y >= -0.17 && y <= 0.2
}

var (
	googleBlue   = tui.Hex("#4285f4")
	googleRed    = tui.Hex("#ea4335")
	googleYellow = tui.Hex("#fbbc05")
	googleGreen  = tui.Hex("#34a853")
)

func googleColor(x, y float64) tui.Color {
	a := angle(x, y)
	switch {
	case x > 0.05 && y >= -0.2 && y <= 0.25, a < 10, a > 318:
		return googleBlue
	case a < 150:
		return googleRed
	case a < 215:
		return googleYellow
	}
	return googleGreen
}

func gemini(x, y float64) bool { return star(x, y, 0, 0, 1.0) }

func geminiColor(_, y float64) tui.Color {
	return tui.Hex("#4285f4").Blend(tui.Hex("#d96570"), (y+1)/2)
}

// mistralRows lists, for each of five rows, the columns (seven of 0.3 each) that are filled.
var mistralRows = [5][]int{{1, 5}, {1, 2, 4, 5}, {1, 2, 3, 4, 5}, {1, 3, 5}, {0, 1, 2, 4, 5, 6}}

var mistralColors = [5]string{"#ffd800", "#ffaf00", "#ff8205", "#fa500f", "#e10500"}

func mistral(x, y float64) bool {
	if math.Abs(x) >= 1.05 || math.Abs(y) >= 1 {
		return false
	}
	column := int((x + 1.05) / 0.3)
	for _, filled := range mistralRows[int((y+1)/0.4)] {
		if filled == column {
			return true
		}
	}
	return false
}

func mistralColor(_, y float64) tui.Color {
	return tui.Hex(mistralColors[max(0, min(4, int((y+1)/0.4)))])
}

func meta(x, y float64) bool {
	for _, cx := range [2]float64{-0.52, 0.52} {
		if r := hypot((x-cx)/0.6, y/0.78); r >= 0.62 && r <= 1.0 {
			return true
		}
	}
	return false
}

func xai(x, y float64) bool {
	return stroke(x, y, -0.72, -0.88, 0.72, 0.88, 0.13) || stroke(x, y, 0.72, -0.88, 0.13, -0.14, 0.13) ||
		stroke(x, y, -0.72, 0.88, -0.13, 0.14, 0.13)
}

func pi(x, y float64) bool {
	y += 0.14 // the glyph is defined below centre; shift it up
	if y >= -0.62 && y <= -0.34 && math.Abs(x) <= 1.0 {
		return true
	}
	if x >= -0.5 && x <= -0.24 && y >= -0.5 && y <= 0.9 {
		return true
	}
	return stroke(x, y, 0.4, -0.4, 0.4, 0.6, 0.13) || stroke(x, y, 0.4, 0.6, 0.6, 0.86, 0.13) ||
		stroke(x, y, 0.6, 0.86, 0.88, 0.72, 0.11)
}

func moon(x, y float64) bool {
	if hypot(x+0.3, y) <= 1.0 && hypot(x-0.15, y+0.2) > 0.9 {
		return true
	}
	return star(x, y, 0.95, -0.55, 0.2) || star(x, y, 0.75, 0.4, 0.13) || star(x, y, 0.4, -0.1, 0.09)
}

func eye(x, y float64) bool {
	// Two overlapping discs make the almond; a ring and a dot make the iris and pupil.
	upper, lower := hypot(x, y*0.7-1.0), hypot(x, y*0.7+1.0)
	if upper > 1.55 || lower > 1.55 {
		return false
	}
	r := hypot(x, y)
	return upper > 1.43 || lower > 1.43 || (r >= 0.36 && r <= 0.6) || r <= 0.17
}

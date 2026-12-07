// Package logo draws the dashboard's logos at any size from one set of
// shapes. Each shape is a function that says whether a point is inside it;
// the rasteriser samples it into Unicode quadrant characters and shades every
// logo the same way, lighter toward the top and deeper toward the bottom.
package logo

import (
	"slices"

	"agenttricks/internal/tui"
)

const (
	aspect  = 1.2 // canvas width over height
	samples = 3   // samples per axis inside each quarter-cell

	// DefaultName is the logo for a provider that has none of its own.
	DefaultName = "moon"
	// Auto and None are the two choices that are not shapes: follow the top
	// provider, or show no logo.
	Auto = "auto"
	None = "none"
)

// entry is one logo: its caption, its colour (fixed or per point) and its shape.
type entry struct {
	name    string
	label   string
	color   string // "#rrggbb" for a single colour; "" when colorAt gives one per point
	colorAt func(x, y float64) tui.Color
	shape   func(x, y float64) bool
}

// entries is every logo in display order.
var entries = []entry{
	{name: "moon", label: "ax", color: "#b4a7ff", shape: moon},
	{name: "anthropic", label: "Anthropic", color: "#d97757", shape: anthropic},
	{name: "claude", label: "Claude", color: "#d97757", shape: claude},
	{name: "openai", label: "OpenAI", color: "#10a37f", shape: openai},
	{name: "codex", label: "Codex", color: "#c0caf5", shape: codex},
	{name: "google", label: "Google", colorAt: googleColor, shape: google},
	{name: "gemini", label: "Gemini", colorAt: geminiColor, shape: gemini},
	{name: "mistral", label: "Mistral", colorAt: mistralColor, shape: mistral},
	{name: "meta", label: "Meta", color: "#0081fb", shape: meta},
	{name: "xai", label: "xAI", color: "#e6e6e6", shape: xai},
	{name: "pi", label: "pi", color: "#7dcfff", shape: pi},
	{name: "eye", label: "wide awake", color: "#e0af68", shape: eye},
}

// providerLogos are the providers that have a logo of their own.
var providerLogos = map[string]string{
	"anthropic": "anthropic", "openai": "openai", "google": "google",
	"mistral": "mistral", "meta": "meta", "xai": "xai",
}

// Names lists the shapes in display order.
func Names() []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	return names
}

// Choices lists what the dash.logo setting accepts: auto, none, then every shape.
func Choices() []string { return append([]string{Auto, None}, Names()...) }

// NameFor is the logo for a provider: its own if it has one, otherwise the moon.
func NameFor(provider string) string {
	if name, ok := providerLogos[provider]; ok {
		return name
	}
	return DefaultName
}

// Resolve turns a choice into the shape to draw: "" for none, the provider's
// logo for auto, and the choice itself otherwise (an unknown choice gets the
// default).
func Resolve(choice, provider string) string {
	switch choice {
	case None:
		return ""
	case Auto:
		return NameFor(provider)
	}
	return find(choice).name
}

// find returns the entry for a name, or the default for an unknown name.
func find(name string) entry {
	if i := slices.IndexFunc(entries, func(e entry) bool { return e.name == name }); i >= 0 {
		return entries[i]
	}
	return entries[0]
}

// Label is the name shown under a logo.
func Label(name string) string { return find(name).label }

// Tint is one representative colour for a logo.
func Tint(name string) tui.Color {
	e := find(name)
	if e.colorAt != nil {
		return e.colorAt(0, 0)
	}
	return tui.Hex(e.color)
}

// Columns is the canvas width in cells for a height in rows; a cell is about
// twice as tall as it is wide.
func Columns(rows int) int { return int(float64(rows)*2*aspect + 0.5) }

// RowsFor is the logo height for a space width columns wide and height rows
// tall; 0 means there is no room.
func RowsFor(width, height int) int {
	switch {
	case width < 84:
		return 0
	case width >= 160 && height >= 58:
		return 18
	case width >= 130 && height >= 46:
		return 14
	case width >= 100 && height >= 34:
		return 10
	}
	return 8
}

package tui

import (
	"testing"

	"agenttricks/internal/ui"
)

func TestDetectDepth(t *testing.T) {
	tests := []struct {
		name  string
		caps  ui.Caps
		env   map[string]string
		depth Depth
	}{
		{"truecolor", ui.Caps{Color: true}, map[string]string{"COLORTERM": "truecolor", "TERM": "xterm"}, DepthTrueColor},
		{"24bit", ui.Caps{Color: true}, map[string]string{"COLORTERM": "24bit"}, DepthTrueColor},
		{"256 colours", ui.Caps{Color: true}, map[string]string{"TERM": "xterm-256color"}, Depth256},
		{"plain xterm", ui.Caps{Color: true}, map[string]string{"TERM": "xterm"}, Depth16},
		{"no colour variable", ui.Caps{Color: true}, map[string]string{"COLORTERM": "truecolor", "NO_COLOR": "1"}, DepthNone},
		{"dumb terminal", ui.Caps{Color: true}, map[string]string{"TERM": "dumb"}, DepthNone},
		{"caps say no colour", ui.Caps{}, map[string]string{"COLORTERM": "truecolor"}, DepthNone},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := DetectDepth(test.caps, func(k string) string { return test.env[k] }); got != test.depth {
				t.Errorf("depth = %d, want %d", got, test.depth)
			}
		})
	}
}

func TestColor(t *testing.T) {
	if got := Hex("#b4a7ff").String(); got != "#b4a7ff" {
		t.Errorf("round trip = %q", got)
	}
	if Hex("nonsense").Set || Hex("#12345").Set {
		t.Error("bad colour text must give the default colour")
	}
	if got := Hex("#000000").Blend(Hex("#ffffff"), 0.5).String(); got != "#808080" {
		t.Errorf("blend = %q", got)
	}
	if (Color{}).Blend(Hex("#ffffff"), 0.5).Set {
		t.Error("blending the default colour must leave it unset")
	}
}

func TestEveryGlyphHasAnASCIIForm(t *testing.T) {
	ascii := Theme{}
	unicode := Theme{Unicode: true}
	for g := GlyphBarFill; g <= GlyphCursor; g++ {
		form := ascii.Glyph(g)
		if form == "" || TextWidth(form) != len(form) {
			t.Errorf("glyph %d has a non-ASCII or empty fallback %q", g, form)
		}
		if unicode.Glyph(g) == "" {
			t.Errorf("glyph %d has no Unicode form", g)
		}
	}
	for level := 0; level < 8; level++ {
		if s := ascii.SparkLevel(level); len(s) != 1 {
			t.Errorf("spark level %d fallback %q", level, s)
		}
	}
}

func TestFoldKeepsTheASCIIThemeASCII(t *testing.T) {
	ascii := DefaultTheme()
	ascii.Unicode = false
	if got := Fold(ascii, "a · b … cé"); got != "a - b ... c?" {
		t.Errorf("Fold = %q", got)
	}
	if got := Fold(DefaultTheme(), "a · b"); got != "a · b" {
		t.Errorf("the Unicode theme must keep its text, got %q", got)
	}
	b := NewBuffer(20, 1)
	DrawText(b, b.Bounds(), "x · y", Style{}, AlignLeft, ascii)
	if line := b.Lines()[0]; line != "x - y" {
		t.Errorf("DrawText in the ASCII theme drew %q", line)
	}
}

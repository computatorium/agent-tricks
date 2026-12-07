package tui

import (
	"strings"
	"testing"

	"agenttricks/internal/ui"
)

func TestThemeAndPrinterShareThePalette(t *testing.T) {
	tones := []ui.Tone{ui.ToneNormal, ui.ToneStrong, ui.ToneDim, ui.ToneFaint, ui.ToneGood, ui.ToneWarn,
		ui.ToneBad, ui.ToneAccent, ui.ToneHeading, ui.ToneLabel}
	for _, depth := range []Depth{Depth16, Depth256, DepthTrueColor} {
		theme := DefaultTheme()
		theme.Depth = depth
		var out strings.Builder
		printer := ui.New(&out, ui.Caps{Color: true, Depth: depth})
		for _, tone := range tones {
			want := theme.Tone(tone).sgr(depth) + "x\x1b[0m"
			if got := printer.PaintTone(tone, "x"); got != want {
				t.Errorf("depth %d tone %d: printer paints %q, theme styles %q", depth, tone, got, want)
			}
		}
	}
}

func TestThemeFieldsMatchThePaletteAtTheDetectedDepth(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		depth Depth
	}{
		{"no colour", map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, DepthNone},
		{"16 colours", map[string]string{"TERM": "xterm"}, Depth16},
		{"256 colours", map[string]string{"TERM": "xterm-256color"}, Depth256},
		{"true colour", map[string]string{"TERM": "xterm", "COLORTERM": "truecolor"}, DepthTrueColor},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			theme := NewTheme(ui.Caps{Color: true, Unicode: true}, func(key string) string { return test.env[key] })
			if theme.Depth != test.depth {
				t.Fatalf("depth = %d, want %d", theme.Depth, test.depth)
			}
			fields := map[ui.Tone]Style{ui.ToneDim: theme.Dim, ui.ToneFaint: theme.Faint, ui.ToneGood: theme.Good,
				ui.ToneWarn: theme.Warn, ui.ToneBad: theme.Bad, ui.ToneAccent: theme.Accent}
			for tone, style := range fields {
				look := ui.LookOf(tone, test.depth)
				if style.FG != look.Color || style.Attrs != look.Attrs {
					t.Errorf("tone %d: theme field %+v, palette %+v", tone, style, look)
				}
			}
		})
	}
}

func TestThemeWithoutColourKeepsErrorsApartFromText(t *testing.T) {
	theme := NewTheme(ui.Caps{Color: true}, func(key string) string { return map[string]string{"NO_COLOR": "1"}[key] })
	if theme.Bad.FG.Set || theme.Bad.Attrs == 0 || theme.Bad == theme.Text {
		t.Errorf("bad = %+v, want attributes only and not the text style", theme.Bad)
	}
}

func TestThemeAtSixteenColoursUsesReadableCodes(t *testing.T) {
	theme := NewTheme(ui.Caps{Color: true}, func(key string) string { return map[string]string{"TERM": "xterm"}[key] })
	tests := []struct {
		name  string
		style Style
		want  string
	}{
		{"dim", theme.Dim, "\x1b[0;2m"},
		{"good", theme.Good, "\x1b[0;32m"},
		{"warn", theme.Warn, "\x1b[0;33m"},
	}
	for _, test := range tests {
		if got := test.style.sgr(Depth16); got != test.want {
			t.Errorf("%s = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestThemeToneWithoutColourUsesAttributes(t *testing.T) {
	theme := DefaultTheme()
	theme.Depth = DepthNone
	if got := theme.Tone(ui.ToneBad); got.FG.Set || got.Attrs != AttrBold|AttrUnderline {
		t.Errorf("bad without colour = %+v", got)
	}
	if got := theme.Tone(ui.ToneNormal); got != (Style{}) {
		t.Errorf("normal = %+v", got)
	}
}

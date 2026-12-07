package ui

import (
	"strings"
	"testing"
)

var allDepths = []Depth{DepthNone, Depth16, Depth256, DepthTrueColor}

// appearance is what a terminal at the depth would show for a look.
func appearance(look Look, depth Depth) string { return look.SGR(depth) }

func TestEveryToneLooksDistinctAtEveryDepth(t *testing.T) {
	// Tones that must be told apart at any depth. Good and Normal share a look
	// without colour, and Strong, Heading and Accent share bold; the first
	// group is the set a reader has to separate to read a status.
	apart := []Tone{ToneNormal, ToneStrong, ToneDim, ToneWarn, ToneBad}
	withColour := []Tone{ToneNormal, ToneStrong, ToneDim, ToneFaint, ToneGood, ToneWarn, ToneBad, ToneAccent}
	for _, depth := range allDepths {
		group := apart
		if depth != DepthNone {
			group = withColour
		}
		seen := map[string]Tone{}
		for _, tone := range group {
			look := appearance(LookOf(tone, depth), depth)
			if other, dup := seen[look]; dup {
				t.Errorf("depth %d: tones %d and %d both look like %q", depth, other, tone, look)
			}
			seen[look] = tone
		}
	}
	if LookOf(ToneFaint, DepthTrueColor).Attrs&AttrItalic == 0 {
		t.Error("faint text is italic at true colour")
	}
	if LookOf(ToneFaint, Depth256).Attrs&AttrItalic != 0 || LookOf(ToneFaint, DepthNone).Attrs&AttrItalic != 0 {
		t.Error("faint text is italic only at true colour")
	}
}

func TestAttributesCarryTheTonesWithoutColour(t *testing.T) {
	tests := []struct {
		tone  Tone
		attrs Attr
	}{
		{ToneStrong, AttrBold}, {ToneHeading, AttrBold}, {ToneBad, AttrBold | AttrUnderline},
		{ToneWarn, AttrUnderline}, {ToneAccent, AttrBold}, {ToneDim, AttrDim}, {ToneFaint, AttrDim},
	}
	for _, test := range tests {
		look := LookOf(test.tone, DepthNone)
		if look.Attrs != test.attrs || look.Color.Set {
			t.Errorf("tone %d without colour = %+v, want attributes %b only", test.tone, look, test.attrs)
		}
	}
}

func TestNoColorAndDumbTerminalWriteNoEscapes(t *testing.T) {
	terminal := terminalInfo{terminal: true, ansi: true, width: 80}
	tests := []struct {
		name string
		env  func(string) string
	}{
		{"NO_COLOR", env("TERM", "xterm-256color", "COLORTERM", "truecolor", "NO_COLOR", "1")},
		{"dumb terminal", env("TERM", "dumb", "COLORTERM", "truecolor")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caps := detect(terminal, test.env, Settings{})
			if caps.Color || caps.Depth != DepthNone {
				t.Fatalf("caps = %+v, want no colour", caps)
			}
			if out := render(caps); strings.Contains(out, "\x1b") {
				t.Errorf("output has escapes:\n%q", out)
			}
		})
	}
}

func TestDepthDetection(t *testing.T) {
	terminal := terminalInfo{terminal: true, ansi: true, width: 80}
	tests := []struct {
		name  string
		env   func(string) string
		info  terminalInfo
		depth Depth
	}{
		{"truecolor", env("COLORTERM", "truecolor", "TERM", "xterm"), terminal, DepthTrueColor},
		{"24bit in capitals", env("COLORTERM", "24BIT"), terminal, DepthTrueColor},
		{"direct terminal", env("TERM", "xterm-direct"), terminal, DepthTrueColor},
		{"256 colours", env("TERM", "xterm-256color"), terminal, Depth256},
		{"plain xterm", env("TERM", "xterm"), terminal, Depth16},
		{"NO_COLOR", env("COLORTERM", "truecolor", "NO_COLOR", "1"), terminal, DepthNone},
		{"dumb", env("TERM", "dumb"), terminal, DepthNone},
		{"a pipe", env("COLORTERM", "truecolor"), terminalInfo{}, DepthNone},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := detect(test.info, test.env, Settings{}).Depth; got != test.depth {
				t.Errorf("depth = %d, want %d", got, test.depth)
			}
		})
	}
}

func TestPrinterPaintsTonesAtTheDetectedDepth(t *testing.T) {
	tests := []struct {
		depth Depth
		want  string
	}{
		{DepthTrueColor, "\x1b[0;3;38;2;68;68;68mx\x1b[0m"},
		{Depth256, "\x1b[0;38;5;238mx\x1b[0m"},
	}
	for _, test := range tests {
		p := New(&strings.Builder{}, Caps{Color: true, Depth: test.depth})
		if got := p.PaintTone(ToneFaint, "x"); got != test.want {
			t.Errorf("depth %d: %q, want %q", test.depth, got, test.want)
		}
	}
	if got := New(&strings.Builder{}, Caps{}).PaintTone(ToneBad, "x"); got != "x" {
		t.Errorf("without colour %q", got)
	}
}

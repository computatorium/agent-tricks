package ui

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite golden files")

func env(pairs ...string) func(string) string {
	values := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		values[pairs[i]] = pairs[i+1]
	}
	return func(name string) string { return values[name] }
}

// render draws the same content under one set of capabilities.
func render(caps Caps) string {
	var out bytes.Buffer
	p := New(&out, caps)
	p.Heading("Settings")
	p.Status(StateOK, "hooks installed")
	p.Status(StateWarn, "model data is old")
	p.Status(StateFail, "check failed")
	p.Pairs([][2]string{{"mode", "auto"}, {"unicode", "on"}})
	p.Table([]string{"Role", "Model", "Note"}, [][]string{
		{"builder", "gpt-6.2-sol", "a very long note that will not fit in a narrow terminal window at all"},
		{"reviewer", "claude-opus-5", "short"},
	})
	p.Line("a %s b %s c", p.Glyph(GlyphArrow), p.Glyph(GlyphDash))
	p.Note("done")
	return out.String()
}

func TestRenderingGolden(t *testing.T) {
	cases := map[string]Caps{
		"plain":       {Width: 80},
		"rich":        {Terminal: true, Color: true, Unicode: true, Motion: true, Width: 50},
		"ascii-color": {Terminal: true, Color: true, Width: 50},
	}
	for name, caps := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name+".golden")
			got := render(caps)
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("output differs from %s:\n%s", path, got)
			}
		})
	}
}

func TestPlainOutputHasNoEscapesOrNonASCII(t *testing.T) {
	got := render(Caps{Width: 80})
	for _, r := range got {
		if r > 127 || r == 0x1b {
			t.Fatalf("plain output contains %q: %s", r, got)
		}
	}
}

func TestDetect(t *testing.T) {
	var pipe bytes.Buffer
	cases := []struct {
		name     string
		settings Settings
		env      func(string) string
		want     Caps
	}{
		{"pipe is plain", Settings{}, env("LANG", "en_US.UTF-8"), Caps{Width: 80}},
		{"columns", Settings{}, env("COLUMNS", "120"), Caps{Width: 120}},
		{"json", Settings{Mode: ModeJSON}, env(), Caps{JSON: true, Width: 80}},
		{"plain", Settings{Mode: ModePlain}, env(), Caps{Width: 80}},
		{"rich into a pipe has no motion", Settings{Mode: ModeRich}, env(), Caps{Color: true, Depth: Depth16, Unicode: true, Width: 80}},
		{"color off beats rich", Settings{Mode: ModeRich, Color: ToggleOff}, env(), Caps{Unicode: true, Width: 80}},
		{"on cannot force a pipe", Settings{Color: ToggleOn}, env(), Caps{Width: 80}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := DetectWith(&pipe, c.env, c.settings); got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestUnicodeTerminal(t *testing.T) {
	cases := []struct {
		env  func(string) string
		want bool
	}{
		{env("LANG", "en_US.UTF-8"), true},
		{env("LANG", "en_US.utf8"), true},
		{env("LANG", "C"), false},
		{env("LC_ALL", "C", "LANG", "en_US.UTF-8"), false},
		{env(), false},
		{env("WT_SESSION", "x"), true},
	}
	for i, c := range cases {
		if got := unicodeTerminal(c.env); got != c.want {
			t.Errorf("case %d: got %t", i, got)
		}
	}
}

func TestParseModeNamesValidValues(t *testing.T) {
	if mode, err := ParseMode(" Rich "); err != nil || mode != ModeRich {
		t.Fatalf("got %q, %v", mode, err)
	}
	if _, err := ParseMode("fancy"); err == nil || !strings.Contains(err.Error(), "auto, rich, plain, json") {
		t.Fatalf("error does not list values: %v", err)
	}
}

func TestProgress(t *testing.T) {
	t.Run("quiet without motion", func(t *testing.T) {
		var out bytes.Buffer
		p := New(&out, Caps{Terminal: true})
		done := p.Progress("working")
		time.Sleep(20 * time.Millisecond)
		done()
		if out.Len() != 0 {
			t.Fatalf("wrote %q", out.String())
		}
	})
	t.Run("fast work shows nothing", func(t *testing.T) {
		var out bytes.Buffer
		p := New(&out, Caps{Terminal: true, Motion: true})
		p.Progress("working")()
		if out.Len() != 0 {
			t.Fatalf("wrote %q", out.String())
		}
	})
	t.Run("slow work shows a spinner and clears it", func(t *testing.T) {
		var out bytes.Buffer
		p := New(&out, Caps{Terminal: true, Motion: true})
		p.delay = time.Millisecond
		done := p.Progress("working")
		time.Sleep(30 * time.Millisecond)
		done()
		done()
		got := out.String()
		if !strings.Contains(got, "| working") || !strings.HasSuffix(got, "\r\x1b[K") {
			t.Fatalf("got %q", got)
		}
	})
}

func TestDetectTerminalFallbacks(t *testing.T) {
	terminal := terminalInfo{terminal: true, ansi: true, width: 100}
	tests := []struct {
		name     string
		env      map[string]string
		settings Settings
		rich     bool
	}{
		{"plain terminal", map[string]string{"LANG": "en_US.UTF-8"}, Settings{}, true},
		{"NO_COLOR gives plain ASCII", map[string]string{"LANG": "en_US.UTF-8", "NO_COLOR": "1"}, Settings{}, false},
		{"dumb terminal", map[string]string{"LANG": "en_US.UTF-8", "TERM": "dumb"}, Settings{}, false},
		{"harness is the caller", map[string]string{"LANG": "en_US.UTF-8"}, Settings{HarnessCaller: true}, false},
		{"rich overrides the harness", map[string]string{"LANG": "en_US.UTF-8"}, Settings{Mode: ModeRich, HarnessCaller: true}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			caps := detect(terminal, func(name string) string { return tc.env[name] }, tc.settings)
			if caps.Color != tc.rich || caps.Unicode != tc.rich || caps.Motion != tc.rich {
				t.Fatalf("%+v, want rich=%t", caps, tc.rich)
			}
		})
	}
}

func TestCleanRemovesTerminalControls(t *testing.T) {
	attacks := map[string]string{
		"osc52":     "a\x1b]52;c;ZXZpbA==\x07b",
		"clear":     "a\x1b[2Jb",
		"c1 csi":    "a\u009b2Jb",
		"rtl":       "a‮b",
		"isolate":   "a⁦b⁩",
		"del":       "a\x7fb",
		"backspace": "a\x08b",
	}
	for name, attack := range attacks {
		got := Clean(attack)
		if strings.ContainsAny(got, "\x1b\x07\x7f\x08\u009b‮⁦⁩") {
			t.Errorf("%s: %q survived as %q", name, attack, got)
		}
	}
	if got := Clean("keep\tthis\nline é"); got != "keep\tthis\nline é" {
		t.Errorf("Clean changed safe text: %q", got)
	}
}

func TestPrinterCleansEveryMethod(t *testing.T) {
	bad := "x\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b‮y"
	for name, caps := range map[string]Caps{
		"plain": {Width: 80},
		"rich":  {Terminal: true, Color: true, Unicode: true, Motion: true, Width: 80},
	} {
		draw := map[string]func(*Printer){
			"Table":   func(p *Printer) { p.Table([]string{bad}, [][]string{{bad, bad}}) },
			"Pairs":   func(p *Printer) { p.Pairs([][2]string{{bad, bad}}) },
			"Status":  func(p *Printer) { p.Status(StateWarn, bad) },
			"Line":    func(p *Printer) { p.Line("%s", bad); p.Line("%v", errors.New(bad)) },
			"Note":    func(p *Printer) { p.Note(bad) },
			"Heading": func(p *Printer) { p.Heading(bad) },
		}
		for method, call := range draw {
			var out bytes.Buffer
			call(New(&out, caps))
			text := out.String()
			if caps.Color {
				// The printer's own styling is the only escape it may write.
				text = regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(text, "")
			}
			if strings.ContainsAny(text, "\x1b\x07\u009b‮") || !strings.Contains(text, "x") {
				t.Errorf("%s %s: unsafe or empty output %q", name, method, out.String())
			}
		}
	}
}

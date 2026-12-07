package dash

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/tui"
)

var escape = tui.Key{Code: tui.KeyEscape}

func TestEnterOpensDetailAndEnterAgainFiltersOnEveryTable(t *testing.T) {
	cases := []struct {
		name string
		keys []tui.Key
		row  string
	}{
		{"providers", []tui.Key{tui.Char('p')}, "Anthropic"},
		{"models", []tui.Key{tui.Char('m')}, "gpt-y"},
		{"sessions", []tui.Key{tui.Char('e')}, "sess-a"},
		{"projects", []tui.Key{tui.Char('e'), tui.Char('v')}, "/work/alpha"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := start(t, setup{})
			h.press(c.keys...)
			h.waitFor(c.row)
			header := h.dev.Lines()[0]
			h.press(enter)
			h.waitFor("Esc back")
			if got := h.dev.Lines()[0]; got != header {
				t.Errorf("opening the detail changed the filter: %q became %q", header, got)
			}
			h.press(enter)
			h.waitUntil(func(s string) bool { return !strings.Contains(s, "Esc back") && h.dev.Lines()[0] != header }, "every screen filtered to the row")
		})
	}
}

func TestEscGoesBackOneLevelEverywhere(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('m'))
	h.waitFor("gpt-y")
	notQuit := func(what string) {
		t.Helper()
		select {
		case <-h.done:
			t.Fatalf("%s quit the dashboard", what)
		case <-time.After(50 * time.Millisecond):
		}
	}
	for _, back := range []tui.Key{escape, {Code: tui.KeyBackspace}, tui.Char('q')} {
		h.press(enter)
		h.waitFor("Esc back")
		h.press(back)
		h.waitFor("Enter open")
		notQuit("going back from the detail pane with " + fmt.Sprintf("%+v", back))
	}
	overlays := []struct {
		open  tui.Key
		title string
	}{{tui.Char('?'), "Help"}, {tui.Char('/'), "Filter ·"}, {tui.Char('f'), "Filter by"}, {tui.Char(':'), "Commands"}}
	for _, o := range overlays {
		h.press(o.open)
		h.waitFor(o.title)
		h.press(escape)
		h.waitUntil(func(s string) bool { return !strings.Contains(s, o.title) }, o.title+" closed by Esc")
		notQuit("closing " + o.title)
	}
	h.press(enter)
	h.waitFor("Esc back")
	h.press(escape, escape) // the pane, then the dashboard
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}
}

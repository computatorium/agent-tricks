package tui

import (
	"strings"
	"testing"
)

var keyedTabs = []Tab{
	{"overview", 'o'}, {"agents", 'g'}, {"providers", 'p'}, {"accounts", 'a'},
	{"models", 'm'}, {"sessions", 'e'}, {"plans & limits", 'n'}, {"settings", 'c'},
}

func underlined(b *Buffer, y int) string {
	var out strings.Builder
	for x := 0; x < b.Size().W; x++ {
		if c := b.At(x, y); c.Style.Attrs&AttrUnderline != 0 {
			out.WriteRune(c.Rune)
		}
	}
	return out.String()
}

func TestKeyedTabsUnderlineEachKey(t *testing.T) {
	b := NewBuffer(120, 1)
	used := DrawKeyedTabs(b, b.Bounds(), keyedTabs, 0, unicodeTheme)
	if got := underlined(b, 0); got != "ogpamenc" {
		t.Errorf("underlined = %q, want the eight keys", got)
	}
	if line := b.Lines()[0]; !strings.Contains(line, "settings(c)") || used > 120 {
		t.Errorf("line %q uses %d columns; a key missing from its label follows it in brackets", line, used)
	}
}

func TestKeyedTabsShrinkInsteadOfOverflowing(t *testing.T) {
	cases := []struct {
		width    int
		selected int
		want     string
	}{
		{70, 0, "overview"},
		{40, 6, "plans & limits"},
		{24, 6, "o g p a m e"},
		{16, 3, "accounts"},
		{10, 3, "accounts"},
	}
	for _, c := range cases {
		b := NewBuffer(c.width, 1)
		used := DrawKeyedTabs(b, b.Bounds(), keyedTabs, c.selected, unicodeTheme)
		line := b.Lines()[0]
		if used > c.width || TextWidth(line) > c.width {
			t.Errorf("width %d: %q overflows (%d columns)", c.width, line, used)
		}
		if !strings.Contains(line, c.want) {
			t.Errorf("width %d: %q lacks the selected tab %q", c.width, line, c.want)
		}
	}
}

func TestKeyedTabsKeepEveryKeyVisibleAt24Columns(t *testing.T) {
	b := NewBuffer(24, 1)
	DrawKeyedTabs(b, b.Bounds(), keyedTabs, 6, unicodeTheme)
	if got := underlined(b, 0); got != "ogpamenc" {
		t.Errorf("underlined keys %q: all eight tabs should show as keys", got)
	}
}

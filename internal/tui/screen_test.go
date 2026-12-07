package tui

import (
	"bytes"
	"strings"
	"testing"
)

func drawn(w, h int, lines ...string) *Buffer {
	b := NewBuffer(w, h)
	for y, line := range lines {
		b.Text(b.Bounds(), 0, y, line, Style{})
	}
	return b
}

func TestScreenWritesOnlyChanges(t *testing.T) {
	var out bytes.Buffer
	screen := NewScreen(&out, DepthTrueColor)
	frame := drawn(40, 5, "hello world", "second line")

	first, err := screen.Render(frame)
	if err != nil || first == 0 {
		t.Fatalf("first frame wrote %d bytes, err %v", first, err)
	}
	out.Reset()
	if count, _ := screen.Render(frame); count != 0 || out.Len() != 0 {
		t.Errorf("identical frame wrote %d bytes", count)
	}

	changed := drawn(40, 5, "hello World", "second line")
	count, _ := screen.Render(changed)
	if count == 0 || count > 16 {
		t.Errorf("one changed cell wrote %d bytes, want 1 to 16: %q", count, out.String())
	}
	if !strings.Contains(out.String(), "W") || strings.Contains(out.String(), "second") {
		t.Errorf("unexpected output %q", out.String())
	}
}

func TestScreenStyleCostsOnlyWhereItChanges(t *testing.T) {
	var out bytes.Buffer
	screen := NewScreen(&out, DepthTrueColor)
	b := NewBuffer(20, 2)
	red := Style{FG: RGB(255, 0, 0)}
	b.Text(b.Bounds(), 0, 0, "abc", red)
	if _, err := screen.Render(b); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Count(got, "38;2;255;0;0") != 1 || !strings.HasSuffix(got, "\x1b[0m") {
		t.Errorf("one run in one colour should set it once and reset at the end: %q", got)
	}
}

func TestScreenRepaintsAfterResizeAndInvalidate(t *testing.T) {
	var out bytes.Buffer
	screen := NewScreen(&out, DepthTrueColor)
	if _, err := screen.Render(drawn(30, 3, "x")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	count, _ := screen.Render(drawn(31, 3, "x"))
	if count == 0 || !strings.Contains(out.String(), "\x1b[2J") {
		t.Errorf("a resize must clear and repaint, wrote %q", out.String())
	}
	out.Reset()
	screen.Invalidate()
	if count, _ := screen.Render(drawn(31, 3, "x")); count == 0 {
		t.Error("Invalidate must force a repaint")
	}
}

func TestScreenOneWritePerFrame(t *testing.T) {
	counter := &countingWriter{}
	screen := NewScreen(counter, DepthNone)
	screen.Render(drawn(30, 3, "one", "two", "three"))
	screen.Render(drawn(30, 3, "one", "2wo", "thr33"))
	if counter.writes != 2 {
		t.Errorf("two frames made %d writes", counter.writes)
	}
}

type countingWriter struct{ writes int }

func (c *countingWriter) Write(p []byte) (int, error) { c.writes++; return len(p), nil }

func TestScreenHandlesWideCharacters(t *testing.T) {
	fake := NewFake(10, 2)
	b := NewBuffer(10, 2)
	b.Text(b.Bounds(), 0, 0, "日本a", Style{})
	if err := fake.Draw(b); err != nil {
		t.Fatal(err)
	}
	if got := fake.Lines()[0]; got != "日本a" {
		t.Errorf("line = %q", got)
	}
	b.Text(b.Bounds(), 1, 0, "x", Style{}) // overwrites the right half of a wide character
	fake.Draw(b)
	if got := fake.Lines()[0]; got != " x本a" {
		t.Errorf("after cutting a wide character: %q", got)
	}
}

func TestDepthDowngrade(t *testing.T) {
	orange := Style{FG: Hex("#ff8800")}
	tests := []struct {
		depth Depth
		want  string
	}{
		{DepthTrueColor, "\x1b[0;38;2;255;136;0m"},
		{Depth256, "\x1b[0;38;5;208m"},
		{Depth16, "\x1b[0;91m"},
		{DepthNone, "\x1b[0m"},
	}
	for _, test := range tests {
		if got := orange.sgr(test.depth); got != test.want {
			t.Errorf("depth %d: %q, want %q", test.depth, got, test.want)
		}
	}
	if got := (Style{Attrs: AttrBold | AttrReverse}).sgr(DepthNone); got != "\x1b[0;1;7m" {
		t.Errorf("attributes survive without colour: %q", got)
	}
}

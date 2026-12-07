package tui

import (
	"strings"
	"testing"
)

// Text that a terminal would act on must never become cells: OSC and CSI in
// both the 7-bit (ESC [) and the C1 (U+009B, U+009D) forms.
func TestTextDropsC1AndEscapeControls(t *testing.T) {
	hostile := "a\u009d52;c;ZXZpbA==\u0007b\u009b2Jc\x1b]0;title\x07d\x1b[2Je\u0090f\u009cg"
	for _, r := range hostile {
		if r >= 0x80 && r <= 0x9f && RuneWidth(r) != 0 {
			t.Errorf("RuneWidth(%U) = %d, want 0", r, RuneWidth(r))
		}
	}
	b := NewBuffer(80, 1)
	b.Text(b.Bounds(), 0, 0, hostile, Style{})
	line := b.Lines()[0]
	for _, r := range line {
		if r < ' ' || (r >= 0x7f && r <= 0x9f) {
			t.Errorf("control %U reached the buffer: %q", r, line)
		}
	}
	if strings.ContainsRune(line, 0x1b) {
		t.Errorf("ESC reached the buffer: %q", line)
	}
}

package dash

import (
	"testing"

	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
)

func TestStyleOfDelegatesToTheTheme(t *testing.T) {
	for _, depth := range []tui.Depth{tui.DepthNone, tui.Depth256, tui.DepthTrueColor} {
		theme := tui.DefaultTheme()
		theme.Depth = depth
		for tone := ui.ToneNormal; tone <= ui.ToneLabel; tone++ {
			if got, want := styleOf(theme, tone), theme.Tone(tone); got != want {
				t.Errorf("depth %d tone %d: %+v, want %+v", depth, tone, got, want)
			}
		}
	}
}

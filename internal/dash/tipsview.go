package dash

import (
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage/app"
)

// tipLines is one line per tip, at most limit of them (all when limit is 0):
// the level mark, the text, a dot and the letter of the screen that shows
// more, or the command when the tip names no screen. On a narrow terminal the
// text is cut, never the letter or command.
func tipLines(theme tui.Theme, list []tips.Tip, width, limit int) []line {
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]line, len(list))
	for i, t := range list {
		tail := screenLetter(t.Screen)
		if tail == "" {
			tail = t.Do
		}
		out[i] = spans(theme, app.TipLine(t, tail, width, theme.Unicode))
	}
	return out
}

// screenLetter is the key of a screen, from the one screen table; "" when
// the ID names no screen.
func screenLetter(id string) string {
	for _, spec := range screenList() {
		if string(spec.id) == id {
			return string(spec.letter)
		}
	}
	return ""
}

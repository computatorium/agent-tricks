package tui

import "unicode"

// Input is a single-line text field with cursor editing, for the filter bar
// and the settings editor.
type Input struct {
	Placeholder string // shown dim while the field is empty and not focused

	text   []rune
	cursor int
}

// NewInput returns a field holding value with the cursor at its end.
func NewInput(value string) *Input {
	in := &Input{}
	in.SetValue(value)
	return in
}

// Value is the text typed so far.
func (in *Input) Value() string { return string(in.text) }

// SetValue replaces the text and moves the cursor to its end.
func (in *Input) SetValue(value string) {
	in.text = []rune(value)
	in.cursor = len(in.text)
}

// Cursor is the cursor's position in characters from the start.
func (in *Input) Cursor() int { return in.cursor }

// Handle applies an editing key and reports whether it was one. Characters
// insert; left, right, home and end move; backspace and delete remove;
// Ctrl-A and Ctrl-E are home and end, Ctrl-U clears before the cursor, Ctrl-K
// after it and Ctrl-W removes the word before it. Enter, Tab and Escape are
// left to the caller.
func (in *Input) Handle(key Key) bool {
	switch key.Code {
	case KeyRune:
		if !unicode.IsPrint(key.Rune) {
			return false
		}
		in.replace(in.cursor, in.cursor, []rune{key.Rune})
	case KeyBackspace:
		if in.cursor > 0 {
			in.replace(in.cursor-1, in.cursor, nil)
		}
	case KeyDelete:
		if in.cursor < len(in.text) {
			in.replace(in.cursor, in.cursor+1, nil)
		}
	case KeyLeft:
		in.cursor = max(in.cursor-1, 0)
	case KeyRight:
		in.cursor = min(in.cursor+1, len(in.text))
	case KeyHome:
		in.cursor = 0
	case KeyEnd:
		in.cursor = len(in.text)
	case KeyCtrl:
		return in.handleControl(key.Rune)
	default:
		return false
	}
	return true
}

func (in *Input) handleControl(letter rune) bool {
	switch letter {
	case 'a':
		in.cursor = 0
	case 'e':
		in.cursor = len(in.text)
	case 'u':
		in.replace(0, in.cursor, nil)
	case 'k':
		in.replace(in.cursor, len(in.text), nil)
	case 'w':
		start := in.cursor
		for start > 0 && unicode.IsSpace(in.text[start-1]) {
			start--
		}
		for start > 0 && !unicode.IsSpace(in.text[start-1]) {
			start--
		}
		in.replace(start, in.cursor, nil)
	default:
		return false
	}
	return true
}

// replace swaps text[from:to] for insert and puts the cursor after it.
func (in *Input) replace(from, to int, insert []rune) {
	updated := make([]rune, 0, len(in.text)-(to-from)+len(insert))
	updated = append(updated, in.text[:from]...)
	updated = append(updated, insert...)
	updated = append(updated, in.text[to:]...)
	in.text = updated
	in.cursor = from + len(insert)
}

// Draw shows the field on the region's first row. The text scrolls sideways
// to keep the cursor in view; when focused the cursor is a reversed cell.
func (in *Input) Draw(b *Buffer, r Rect, focused bool, theme Theme) {
	if r.Empty() {
		return
	}
	if len(in.text) == 0 && !focused {
		DrawText(b, r, in.Placeholder, theme.Faint, AlignLeft, theme)
		return
	}
	start := 0
	for start < in.cursor && TextWidth(string(in.text[start:in.cursor])) > r.W-1 {
		start++
	}
	x := r.X
	for i := start; i < len(in.text); i++ {
		x += b.Text(r, x, r.Y, string(in.text[i]), theme.Text)
	}
	if focused {
		cursorX := r.X + TextWidth(string(in.text[start:in.cursor]))
		under := " "
		if in.cursor < len(in.text) {
			under = string(in.text[in.cursor])
		}
		b.Text(r, cursorX, r.Y, under, theme.Text.With(AttrReverse))
	}
}

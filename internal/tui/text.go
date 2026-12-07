package tui

import "strings"

// Align places text inside a region wider than the text.
type Align int

const (
	AlignLeft Align = iota
	AlignRight
	AlignCenter
)

// Truncate shortens text to at most limit columns, ending it with ellipsis
// when something was cut. Text that fits is returned unchanged.
func Truncate(text string, limit int, ellipsis string) string {
	if limit <= 0 {
		return ""
	}
	if TextWidth(text) <= limit {
		return text
	}
	room := limit - TextWidth(ellipsis)
	if room < 0 {
		return strings.Repeat(".", limit)
	}
	var kept strings.Builder
	used := 0
	for _, r := range text {
		w := RuneWidth(r)
		if used+w > room {
			break
		}
		kept.WriteRune(r)
		used += w
	}
	return kept.String() + ellipsis
}

// Pad returns text aligned in exactly width columns, truncating with an
// ellipsis when it is too long.
func Pad(text string, width int, align Align, ellipsis string) string {
	text = Truncate(text, width, ellipsis)
	gap := width - TextWidth(text)
	switch align {
	case AlignRight:
		return strings.Repeat(" ", gap) + text
	case AlignCenter:
		return strings.Repeat(" ", gap/2) + text + strings.Repeat(" ", gap-gap/2)
	}
	return text + strings.Repeat(" ", gap)
}

// Span is a piece of text in one style.
type Span struct {
	Text  string
	Style Style
}

// asciiForms are the ASCII spellings of the symbols text commonly carries.
var asciiForms = map[rune]string{'·': "-", '…': "...", '—': "-", '–': "-", '→': "->", '×': "x", '•': "*", '‘': "'", '’': "'", '“': `"`, '”': `"`}

// Fold makes text safe for a theme without Unicode: every non-ASCII character
// becomes its ASCII form, or "?" when it has none. With Unicode on, text is
// returned unchanged.
func Fold(theme Theme, text string) string {
	if theme.Unicode || isASCII(text) {
		return text
	}
	var out strings.Builder
	for _, r := range text {
		switch form, ok := asciiForms[r]; {
		case r < 0x80:
			out.WriteRune(r)
		case ok:
			out.WriteString(form)
		case RuneWidth(r) == 0:
		default:
			out.WriteByte('?')
		}
	}
	return out.String()
}

func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}

// DrawText draws one line of text in a region, aligned and cut with an
// ellipsis when it does not fit. Only the first row of the region is used.
func DrawText(b *Buffer, r Rect, text string, style Style, align Align, theme Theme) {
	if r.Empty() {
		return
	}
	fitted := Truncate(Fold(theme, text), r.W, theme.Glyph(GlyphEllipsis))
	offset := 0
	switch align {
	case AlignRight:
		offset = r.W - TextWidth(fitted)
	case AlignCenter:
		offset = (r.W - TextWidth(fitted)) / 2
	}
	b.Text(r, r.X+offset, r.Y, fitted, style)
}

// DrawSpans draws consecutive styled pieces on one line, cutting the line
// with an ellipsis at the end of the region when it is too long. It returns
// the columns used.
func DrawSpans(b *Buffer, r Rect, spans []Span, theme Theme) int {
	if r.Empty() {
		return 0
	}
	total := 0
	spans = append([]Span(nil), spans...)
	for i := range spans {
		spans[i].Text = Fold(theme, spans[i].Text)
		total += TextWidth(spans[i].Text)
	}
	ellipsis := theme.Glyph(GlyphEllipsis)
	limit := r.W
	if total > r.W {
		limit = r.W - TextWidth(ellipsis)
	}
	x := r.X
	for _, span := range spans {
		room := r.X + limit - x
		if room <= 0 {
			break
		}
		text := Truncate(span.Text, room, "")
		x += b.Text(r, x, r.Y, text, span.Style)
	}
	if total > r.W {
		x += b.Text(r, x, r.Y, ellipsis, spans[len(spans)-1].Style)
	}
	return x - r.X
}

package report

import (
	"strings"
	"unicode"

	"agenttricks/internal/tui"
)

// Wrap breaks toned text into lines of at most width columns, at spaces where
// it can and inside a word only when the word alone is wider than a line. Each
// line keeps the tones of its words and has no leading or trailing space.
func Wrap(text Parts, width int) []Parts {
	width = max(width, 1)
	var lines []Parts
	var current Parts
	used := 0
	flush := func() {
		if used > 0 {
			lines = append(lines, current)
		}
		current, used = nil, 0
	}
	for _, word := range words(text) {
		w := word.Width()
		if used > 0 && used+1+w > width {
			flush()
		}
		for w > width {
			head, rest := splitWord(word, width)
			if used > 0 {
				flush()
			}
			lines = append(lines, head)
			word, w = rest, rest.Width()
		}
		if used > 0 {
			current = append(current, Part{Text: " ", Tone: word[0].Tone})
			used++
		}
		current = append(current, word...)
		used += w
	}
	flush()
	return lines
}

// words splits parts at whitespace into words that keep their tones.
func words(text Parts) []Parts {
	var out []Parts
	var word Parts
	end := func() {
		if len(word) > 0 {
			out = append(out, word)
		}
		word = nil
	}
	for _, part := range text {
		var piece strings.Builder
		for _, r := range part.Text {
			if unicode.IsSpace(r) {
				if piece.Len() > 0 {
					word = append(word, Part{Text: piece.String(), Tone: part.Tone})
					piece.Reset()
				}
				end()
				continue
			}
			piece.WriteRune(r)
		}
		if piece.Len() > 0 {
			word = append(word, Part{Text: piece.String(), Tone: part.Tone})
		}
	}
	end()
	return out
}

// splitWord cuts the first width columns off a word.
func splitWord(word Parts, width int) (head, rest Parts) {
	room := width
	for i, part := range word {
		var kept strings.Builder
		for j, r := range part.Text {
			w := tui.RuneWidth(r)
			if w > room && room != width { // a rune wider than the line still has to go somewhere
				if kept.Len() > 0 {
					head = append(head, Part{Text: kept.String(), Tone: part.Tone})
				}
				rest = append(Parts{{Text: part.Text[j:], Tone: part.Tone}}, word[i+1:]...)
				return head, rest
			}
			kept.WriteRune(r)
			room -= w
		}
		head = append(head, Part{Text: kept.String(), Tone: part.Tone})
	}
	return head, nil
}

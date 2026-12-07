package report

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Clean makes text from a log, a file or a network response safe to print:
// it removes C0 and C1 controls (which terminals read as commands, such as an
// OSC clipboard write or a screen clear), DEL, bidirectional overrides and
// isolates, and line and paragraph separators. A newline or tab becomes a
// space so a name stays on one line, and invalid UTF-8 becomes U+FFFD.
func Clean(text string) string {
	if !needsCleaning(text) {
		return text
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unsafeRune(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "�"))
}

func needsCleaning(text string) bool {
	if !utf8.ValidString(text) {
		return true
	}
	for _, r := range text {
		if r == '\n' || r == '\t' || r == '\r' || unsafeRune(r) {
			return true
		}
	}
	return false
}

// unsafeRune reports runes that must never reach a terminal.
func unsafeRune(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7f && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f, r == 0x2028, r == 0x2029:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// SafeJSON encodes v as JSON in which no character a terminal could act on
// appears literally: invalid UTF-8 becomes U+FFFD (encoding/json does that)
// and C1 controls and bidirectional characters inside strings are written as
// \u escapes, which decode to the same text.
func SafeJSON(v any) (json.RawMessage, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	for _, r := range string(data) {
		if unsafeRune(r) {
			fmt.Fprintf(&out, `\u%04x`, r)
			continue
		}
		out.WriteRune(r)
	}
	return json.RawMessage(out.String()), nil
}

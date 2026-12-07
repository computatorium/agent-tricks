package tui

import (
	"unicode/utf8"
)

// KeyCode names what a Key is.
type KeyCode int

const (
	KeyRune KeyCode = iota // a printable character; see Key.Rune
	KeyEnter
	KeyTab
	KeyShiftTab
	KeyBackspace
	KeyEscape
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyDelete
	KeyCtrl // control plus a letter; Key.Rune is the lower-case letter
)

// Key is one key press.
type Key struct {
	Code KeyCode
	Rune rune // the character for KeyRune, the letter for KeyCtrl, else 0
}

// Char is the Key for a printable character.
func Char(r rune) Key { return Key{Code: KeyRune, Rune: r} }

// Ctrl is the Key for control plus a lower-case letter.
func Ctrl(letter rune) Key { return Key{Code: KeyCtrl, Rune: letter} }

// Is reports whether k is the printable character r.
func (k Key) Is(r rune) bool { return k.Code == KeyRune && k.Rune == r }

const (
	byteEscape    = 0x1b
	byteDelete    = 0x7f
	byteBackspace = 0x08
)

// DecodeKeys splits terminal input into keys. Bytes that cannot be decoded yet
// because the input ends inside a UTF-8 character or an escape sequence come
// back as rest, to be prepended to the next read. A lone escape byte at the
// end of data is the Escape key. Function keys, mouse reports, unknown
// sequences and Alt+key are dropped without leaking their bytes as text.
func DecodeKeys(data []byte) (keys []Key, rest []byte) { return decodeKeys(data, true) }

// decodeKeys is DecodeKeys. With final false, a lone escape byte at the end
// of data is not yet the Escape key: it may be the start of a sequence whose
// rest has not arrived, so it comes back as rest for the caller to settle.
func decodeKeys(data []byte, final bool) (keys []Key, rest []byte) {
	for i := 0; i < len(data); {
		b := data[i]
		switch {
		case b == byteEscape:
			if !final && i == len(data)-1 {
				return keys, data[i:]
			}
			key, size, complete := decodeEscape(data[i:])
			if !complete {
				return keys, data[i:]
			}
			if size > 0 && key.Code != keyNone {
				keys = append(keys, key)
			}
			i += max(size, 1)
		case b < utf8.RuneSelf:
			if key, ok := controlKey(b); ok {
				keys = append(keys, key)
			} else if b >= ' ' && b != byteDelete {
				keys = append(keys, Char(rune(b)))
			} else if b == byteDelete {
				keys = append(keys, Key{Code: KeyBackspace})
			}
			i++
		default:
			if !utf8.FullRune(data[i:]) {
				return keys, data[i:]
			}
			r, size := utf8.DecodeRune(data[i:])
			if r != utf8.RuneError {
				keys = append(keys, Char(r))
			}
			i += size
		}
	}
	return keys, nil
}

// keyNone marks a sequence that was understood but is not a key ax uses.
const keyNone KeyCode = -1

func controlKey(b byte) (Key, bool) {
	switch b {
	case '\r', '\n':
		return Key{Code: KeyEnter}, true
	case '\t':
		return Key{Code: KeyTab}, true
	case byteBackspace:
		return Key{Code: KeyBackspace}, true
	}
	if b >= 1 && b <= 26 {
		return Ctrl(rune('a' + b - 1)), true
	}
	return Key{}, false
}

// decodeEscape reads one sequence that starts with ESC. size is the bytes it
// used; complete is false when more input is needed to tell.
func decodeEscape(data []byte) (key Key, size int, complete bool) {
	if len(data) == 1 {
		return Key{Code: KeyEscape}, 1, true
	}
	switch data[1] {
	case '[':
		return decodeCSI(data)
	case 'O':
		if len(data) < 3 {
			return Key{}, 0, false
		}
		return finalKey(data[2], nil), 3, true
	case byteEscape:
		return Key{Code: keyNone}, 2, true
	}
	// Alt+key: ESC then one character, which is dropped with it.
	if !utf8.FullRune(data[1:]) {
		return Key{}, 0, false
	}
	_, width := utf8.DecodeRune(data[1:])
	return Key{Code: keyNone}, 1 + width, true
}

// decodeCSI reads ESC [ parameters final. The final byte is the first one from
// '@' to '~'.
func decodeCSI(data []byte) (Key, int, bool) {
	end := 2
	for end < len(data) && (data[end] < 0x40 || data[end] > 0x7e) {
		end++
	}
	if end == len(data) {
		return Key{}, 0, false
	}
	return finalKey(data[end], data[2:end]), end + 1, true
}

// finalKey names the key a CSI or SS3 sequence ends in. params is the text
// between the introducer and the final byte; it is nil for SS3.
func finalKey(final byte, params []byte) Key {
	switch final {
	case 'A':
		return Key{Code: KeyUp}
	case 'B':
		return Key{Code: KeyDown}
	case 'C':
		return Key{Code: KeyRight}
	case 'D':
		return Key{Code: KeyLeft}
	case 'H':
		return Key{Code: KeyHome}
	case 'F':
		return Key{Code: KeyEnd}
	case 'Z':
		return Key{Code: KeyShiftTab}
	case '~':
		return tildeKey(params)
	}
	return Key{Code: keyNone}
}

// tildeKey names the editing keys, which arrive as ESC [ number ~, with an
// optional ;modifier after the number.
func tildeKey(params []byte) Key {
	number := 0
	for _, c := range params {
		if c < '0' || c > '9' {
			break
		}
		number = number*10 + int(c-'0')
	}
	switch number {
	case 1, 7:
		return Key{Code: KeyHome}
	case 4, 8:
		return Key{Code: KeyEnd}
	case 3:
		return Key{Code: KeyDelete}
	case 5:
		return Key{Code: KeyPageUp}
	case 6:
		return Key{Code: KeyPageDown}
	}
	return Key{Code: keyNone}
}

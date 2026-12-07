package tui

import (
	"reflect"
	"testing"
)

func TestDecodeKeys(t *testing.T) {
	esc, up, left, right := Key{Code: KeyEscape}, Key{Code: KeyUp}, Key{Code: KeyLeft}, Key{Code: KeyRight}
	tests := []struct {
		name  string
		input string
		keys  []Key
		rest  string
	}{
		{"lone escape", "\x1b", []Key{esc}, ""},
		{"up arrow", "\x1b[A", []Key{up}, ""},
		{"page up, F1 and Alt+x are dropped", "\x1b[5~\x1bOP\x1bx", []Key{{Code: KeyPageUp}}, ""},
		{"arrows then a letter", "\x1b[C\x1b[C\x1b[Dq", []Key{right, right, left, Char('q')}, ""},
		{"letter, tab and shift-tab", "l\t\x1b[Z", []Key{Char('l'), {Code: KeyTab}, {Code: KeyShiftTab}}, ""},
		{"SS3 arrows", "\x1bOC\x1bOD", []Key{right, left}, ""},
		{"enter in both forms", "\r\n", []Key{{Code: KeyEnter}, {Code: KeyEnter}}, ""},
		{"backspace in both forms", "\x7f\x08", []Key{{Code: KeyBackspace}, {Code: KeyBackspace}}, ""},
		{"control letters", "\x03\x04\x01", []Key{Ctrl('c'), Ctrl('d'), Ctrl('a')}, ""},
		{"home end delete in tilde form", "\x1b[1~\x1b[4~\x1b[3~\x1b[7~\x1b[8~", []Key{{Code: KeyHome}, {Code: KeyEnd}, {Code: KeyDelete}, {Code: KeyHome}, {Code: KeyEnd}}, ""},
		{"home end letters", "\x1b[H\x1b[F\x1bOH\x1bOF", []Key{{Code: KeyHome}, {Code: KeyEnd}, {Code: KeyHome}, {Code: KeyEnd}}, ""},
		{"page down with modifier", "\x1b[6;5~", []Key{{Code: KeyPageDown}}, ""},
		{"function key with parameters", "\x1b[15~x", []Key{Char('x')}, ""},
		{"mouse report is dropped", "\x1b[<0;10;20Mq", []Key{Char('q')}, ""},
		{"utf-8 text", "é日", []Key{Char('é'), Char('日')}, ""},
		{"alt plus a multi-byte character", "\x1bé!", []Key{Char('!')}, ""},
		{"double escape is one dropped chord", "\x1b\x1bq", []Key{Char('q')}, ""},
		{"incomplete csi waits", "a\x1b[1;", []Key{Char('a')}, "\x1b[1;"},
		{"incomplete ss3 waits", "\x1bO", nil, "\x1bO"},
		{"incomplete utf-8 waits", "a\xe6\x97", []Key{Char('a')}, "\xe6\x97"},
		{"invalid utf-8 is skipped", "\xffa", []Key{Char('a')}, ""},
		{"nul is ignored", "\x00a", []Key{Char('a')}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			keys, rest := DecodeKeys([]byte(test.input))
			if !reflect.DeepEqual(keys, test.keys) || string(rest) != test.rest {
				t.Errorf("DecodeKeys(%q) = %v, %q; want %v, %q", test.input, keys, rest, test.keys, test.rest)
			}
		})
	}
}

func TestDecodeKeysResumesAfterRest(t *testing.T) {
	_, rest := DecodeKeys([]byte("\x1b[1;"))
	keys, rest := DecodeKeys(append(rest, "5C"...))
	if len(rest) != 0 || !reflect.DeepEqual(keys, []Key{{Code: KeyRight}}) {
		t.Errorf("resumed decode = %v, %q", keys, rest)
	}
}

func TestTrailingEscapeWaitsWhenNotFinal(t *testing.T) {
	keys, rest := decodeKeys([]byte("\x1b"), false)
	if len(keys) != 0 || string(rest) != "\x1b" {
		t.Errorf("a trailing ESC must stay pending: %v, %q", keys, rest)
	}
	keys, rest = decodeKeys([]byte("\x1b"+"[A"), false)
	if !reflect.DeepEqual(keys, []Key{{Code: KeyUp}}) || len(rest) != 0 {
		t.Errorf("arrow = %v, %q", keys, rest)
	}
}

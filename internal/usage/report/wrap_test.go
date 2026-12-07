package report

import (
	"strings"
	"testing"
)

func TestWrap(t *testing.T) {
	tests := []struct {
		name  string
		text  Parts
		width int
		want  []string
	}{
		{"fits", P(ToneNormal, "one two"), 20, []string{"one two"}},
		{"breaks at spaces", P(ToneNormal, "one two three"), 7, []string{"one two", "three"}},
		{"collapses spaces", P(ToneNormal, "one   two "), 20, []string{"one two"}},
		{"long word is split", P(ToneNormal, "abcdefghij"), 4, []string{"abcd", "efgh", "ij"}},
		{"empty", nil, 10, nil},
		{"wide runes", P(ToneNormal, "日本語日本語"), 4, []string{"日本", "語日", "本語"}},
		{"narrower than a rune", P(ToneNormal, "日本"), 1, []string{"日", "本"}},
	}
	for _, tc := range tests {
		var got []string
		for _, l := range Wrap(tc.text, tc.width) {
			got = append(got, l.Plain())
		}
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWrapKeepsTones(t *testing.T) {
	text := append(P(ToneDim, "run "), P(ToneAccent, "ax resume abc")...)
	lines := Wrap(text, 7)
	if len(lines) < 2 || lines[0][0].Tone != ToneDim || lines[1][len(lines[1])-1].Tone != ToneAccent {
		t.Errorf("lines = %#v", lines)
	}
}

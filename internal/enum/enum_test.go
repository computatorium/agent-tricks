package enum

import (
	"slices"
	"strings"
	"testing"
)

type colour string

var colours = []colour{"red", "green", "blue"}

func TestParse(t *testing.T) {
	tests := []struct {
		text string
		want colour
		fail bool
	}{
		{"red", "red", false},
		{"  GREEN ", "green", false},
		{"purple", "", true},
		{"", "", true},
	}
	for _, tc := range tests {
		got, err := Parse("colour", tc.text, colours)
		if (err != nil) != tc.fail || got != tc.want {
			t.Errorf("Parse(%q) = %q, %v", tc.text, got, err)
		}
		if tc.fail && !strings.Contains(err.Error(), "red, green, blue") {
			t.Errorf("error %q does not list the valid values", err)
		}
	}
}

func TestParseList(t *testing.T) {
	tests := []struct {
		text string
		want []colour
		fail bool
	}{
		{"", nil, false},
		{"red,blue", []colour{"red", "blue"}, false},
		{"blue, red ,blue", []colour{"blue", "red"}, false},
		{"red,,green", []colour{"red", "green"}, false},
		{"red,pink", nil, true},
	}
	for _, tc := range tests {
		got, err := ParseList("colour", tc.text, colours)
		if (err != nil) != tc.fail || !slices.Equal(got, tc.want) {
			t.Errorf("ParseList(%q) = %v, %v", tc.text, got, err)
		}
	}
}

func TestJoin(t *testing.T) {
	if got := Join(colours, "|"); got != "red|green|blue" {
		t.Fatal(got)
	}
	if got := Join[colour](nil, ","); got != "" {
		t.Fatal(got)
	}
}

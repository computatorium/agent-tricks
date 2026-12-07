package workflow

import (
	"strings"
	"testing"
	"unicode/utf8"

	"agenttricks/internal/research"
)

// The focus and seed share a rune budget even when a character spans several bytes.
func TestPublicTermsNeverPanicsOnWideFocus(t *testing.T) {
	cases := []struct{ name, seed, focus string }{
		{"ascii", "quantum error correction", "additional sources for limits"},
		{"wide focus", "seed text", "additional sources for " + strings.Repeat("研", 80)},
		{"huge focus", "seed", strings.Repeat("x", 1000)},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := publicTerms(tc.seed, tc.focus)
			if n := utf8.RuneCountInString(got); n > research.MaxBrokerQuery {
				t.Fatalf("%d runes, over %d", n, research.MaxBrokerQuery)
			}
		})
	}
}

package testenv

import (
	"regexp"
	"sync"
	"testing"
)

// proseGap is two or more spaces between words inside prose. A figure and its
// caption are joined by one space, or by a dot when the caption starts a new
// clause; two spaces are right only between table columns and as indentation.
var proseGap = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[\p{L}\p{N}%)]  +\p{L}`) })

// HasProseGap reports whether text has two or more spaces between words.
func HasProseGap(text string) bool { return proseGap().MatchString(text) }

// CheckProse fails the test once for each text with a prose gap; where names the view.
func CheckProse(t testing.TB, where string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if HasProseGap(text) {
			t.Errorf("%s: two spaces inside prose in %q; join with one space or a dot", where, text)
		}
	}
}

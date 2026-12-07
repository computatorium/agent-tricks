package research

import (
	"fmt"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Shared pieces of the keyless API adapters in api_*.go.

// clip keeps at most count sources; services differ in how strictly they obey a page size.
func clip(found []Source, count int) []Source {
	if count >= 0 && len(found) > count {
		return found[:count]
	}
	return found
}

// inWindow drops results outside the requested dates, for services that cannot
// filter by date themselves. A result with no date cannot be shown to fit.
func inWindow(s Search, found []Source) []Source {
	if s.Since == "" && s.Until == "" {
		return found
	}
	var kept []Source
	for _, f := range found {
		if inDateRange(f.Date, s.Since, s.Until) {
			kept = append(kept, f)
		}
	}
	return kept
}

// dated reports whether the request limits dates, which services that give no
// publication date cannot honour.
func dated(s Search) bool { return s.Since != "" || s.Until != "" }

// unixBound turns a YYYY-MM-DD bound into Unix seconds, the end bound at the last second of the day.
func unixBound(day string, end bool) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	if end {
		t = t.Add(24*time.Hour - time.Second)
	}
	return fmt.Sprint(t.Unix())
}

// unixDate formats Unix seconds as a day.
func unixDate(seconds int64) string {
	if seconds <= 0 {
		return ""
	}
	return time.Unix(seconds, 0).UTC().Format(time.DateOnly)
}

// spaced joins a leading label and text with a separator, skipping empty parts.
func spaced(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// bounds returns the request's dates with open ends filled in.
func bounds(s Search, open string, openEnd string) (string, string) {
	since, until := open, openEnd
	if s.Since != "" {
		since = s.Since
	}
	if s.Until != "" {
		until = s.Until
	}
	return since, until
}

// parenthesesLiteral restores the parentheses wiki titles use, which URL
// escaping turns into %28 and %29.
var parenthesesLiteral = strings.NewReplacer("%28", "(", "%29", ")")

// markupText removes tags and entities from a highlighted snippet without
// inserting spaces where the markup cut a sentence.
func markupText(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return s
	}
	var text strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	for z.Next() != html.ErrorToken {
		if tok := z.Token(); tok.Type == html.TextToken {
			text.WriteString(tok.Data)
		}
	}
	return text.String()
}

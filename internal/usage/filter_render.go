package usage

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// String is the canonical text of the filter; ParseFilter reads it back.
func (f Filter) String() string {
	var terms []string
	if f.Range != "" {
		terms = append(terms, string(f.Range))
	}
	if !f.Since.IsZero() {
		terms = append(terms, "since:"+quoteIfSpaced(formatInstant(f.Since, false)))
	}
	if !f.Until.IsZero() {
		terms = append(terms, "until:"+quoteIfSpaced(formatInstant(f.Until, true)))
	}
	for _, word := range f.Any {
		excluded, text := signed(word)
		terms = append(terms, sign(excluded)+quoteIfSpaced(text))
	}
	for _, d := range []Dimension{DimProvider, DimAccount, DimModel, DimHarness, DimProject, DimSession} {
		if term := nameTerm(d, f.lists(d)); term != "" {
			terms = append(terms, term)
		}
	}
	if len(f.Billing) > 0 {
		terms = append(terms, "billing:"+joinBillings(f.Billing))
	}
	if f.HasSubagent {
		terms = append(terms, "subagent:"+map[bool]string{true: "yes", false: "no"}[f.Subagent])
	}
	return strings.Join(append(terms, f.thresholdTerms()...), " ")
}

// lists reads a name list from a copy, so reading never changes the filter.
func (f Filter) lists(d Dimension) []string { return *f.list(d) }

func sign(excluded bool) string {
	if excluded {
		return "!"
	}
	return ""
}

// quoteIfSpaced quotes a value that would not read back as itself: one with
// spaces, tabs, newlines, commas, quotes or backslashes.
func quoteIfSpaced(text string) string {
	if !strings.ContainsAny(text, " \t\n,\"\\") {
		return text
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// nameTerm writes a name list; when every item excludes, one ! covers them.
func nameTerm(d Dimension, items []string) string {
	if len(items) == 0 {
		return ""
	}
	allExcluded := true
	parts := make([]string, len(items))
	for i, item := range items {
		excluded, text := signed(item)
		allExcluded = allExcluded && excluded
		parts[i] = quoteIfSpaced(text)
		if excluded {
			parts[i] = "!" + parts[i]
		}
	}
	if allExcluded {
		for i := range parts {
			parts[i] = strings.TrimPrefix(parts[i], "!")
		}
		return "!" + string(d) + ":" + strings.Join(parts, ",")
	}
	return string(d) + ":" + strings.Join(parts, ",")
}

func joinBillings(list []Billing) string {
	names := make([]string, len(list))
	for i, kind := range list {
		names[i] = string(kind)
	}
	return strings.Join(names, ",")
}

// formatInstant writes a local date when parsing that date reproduces the bound.
// Otherwise it preserves the instant using RFC 3339 with fractional seconds.
func formatInstant(t time.Time, endOfDay bool) string {
	date := t.Local().Format(time.DateOnly)
	if bound, err := dateBound(date, endOfDay); err == nil && bound.Equal(t) {
		return date
	}
	return t.Format(time.RFC3339Nano)
}

func (f Filter) thresholdTerms() []string {
	var terms []string
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	if f.MinCost > 0 {
		terms = append(terms, "cost>"+number(f.MinCost))
	}
	if f.MaxCost > 0 {
		terms = append(terms, "cost<"+number(f.MaxCost))
	}
	if f.MinTokens > 0 {
		terms = append(terms, "tokens>"+formatTokenCount(f.MinTokens))
	}
	if f.MaxTokens > 0 {
		terms = append(terms, "tokens<"+formatTokenCount(f.MaxTokens))
	}
	return terms
}

func formatTokenCount(n int64) string {
	switch {
	case n%1_000_000 == 0:
		return fmt.Sprintf("%dM", n/1_000_000)
	case n%1000 == 0:
		return fmt.Sprintf("%dk", n/1000)
	}
	return strconv.FormatInt(n, 10)
}

// Describe says what the filter selects as a plain fragment, such as
// "Anthropic · opus models · last 7 days · rows over $1".
func (f Filter) Describe() string {
	var parts []string
	parts = append(parts, f.nameParts()...)
	for _, word := range f.Any {
		excluded, text := signed(word)
		parts = append(parts, sign(excluded)+"matching "+text)
	}
	if len(f.Billing) > 0 {
		parts = append(parts, joinBillings(f.Billing)+" billing")
	}
	if f.HasSubagent {
		parts = append(parts, map[bool]string{true: "subagents only", false: "main thread only"}[f.Subagent])
	}
	parts = append(parts, f.periodPhrase())
	parts = append(parts, f.thresholdPhrases()...)
	return capitalize(strings.Join(parts, " · "))
}

func (f Filter) nameParts() []string {
	var parts []string
	for _, d := range []Dimension{DimProvider, DimAccount, DimModel, DimHarness, DimProject, DimSession} {
		items := f.lists(d)
		if len(items) == 0 {
			continue
		}
		var include, exclude []string
		for _, item := range items {
			excluded, text := signed(item)
			text = strings.Trim(strings.TrimPrefix(text, exactPrefix), "*")
			if excluded {
				exclude = append(exclude, text)
			} else {
				include = append(include, text)
			}
		}
		if len(include) > 0 {
			parts = append(parts, nounPhrase(d, strings.Join(include, " or ")))
		}
		if len(exclude) > 0 {
			parts = append(parts, "not "+nounPhrase(d, strings.Join(exclude, " or ")))
		}
	}
	return parts
}

func nounPhrase(d Dimension, names string) string {
	switch d {
	case DimProvider:
		return names
	case DimModel:
		return names + " models"
	case DimHarness:
		return names + " harness"
	}
	return string(d) + " " + names
}

func (f Filter) periodPhrase() string {
	var phrase string
	switch f.EffectiveRange() {
	case Range7d:
		phrase = "last 7 days"
	case Range30d:
		phrase = "last 30 days"
	case RangeAll:
		phrase = "all time"
	default:
		phrase = "today"
	}
	switch {
	case !f.Since.IsZero() && !f.Until.IsZero():
		return "from " + formatInstant(f.Since, false) + " to " + formatInstant(f.Until, true)
	case !f.Since.IsZero():
		return "since " + formatInstant(f.Since, false)
	case !f.Until.IsZero():
		return "until " + formatInstant(f.Until, true)
	}
	return phrase
}

func (f Filter) thresholdPhrases() []string {
	var parts []string
	dollars := func(v float64) string { return "$" + strconv.FormatFloat(v, 'f', -1, 64) }
	if f.MinCost > 0 {
		parts = append(parts, "rows over "+dollars(f.MinCost))
	}
	if f.MaxCost > 0 {
		parts = append(parts, "rows under "+dollars(f.MaxCost))
	}
	if f.MinTokens > 0 {
		parts = append(parts, "rows over "+formatTokenCount(f.MinTokens)+" tokens")
	}
	if f.MaxTokens > 0 {
		parts = append(parts, "rows under "+formatTokenCount(f.MaxTokens)+" tokens")
	}
	return parts
}

func capitalize(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if first == utf8.RuneError {
		return text
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

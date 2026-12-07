package usage

import (
	"strings"
	"time"
	"unicode/utf8"
)

// signed splits a filter term into whether it excludes and the text to match.
func signed(term string) (excluded bool, text string) {
	if rest, ok := strings.CutPrefix(term, "!"); ok {
		return true, rest
	}
	if rest, ok := strings.CutPrefix(term, "-"); ok {
		return true, rest
	}
	return false, term
}

// exactPrefix in front of a name term makes it match only a value equal to
// the rest: model:=gpt-5 finds gpt-5 and not gpt-5-mini.
const exactPrefix = "="

// termMatches reports whether a name term matches a value: equal, a
// substring, or a glob with * and ? that covers the whole value or the part
// after any separator (so opus* finds claude-opus-4). A term that starts with
// = must equal the value.
func termMatches(term, value string) bool {
	term, value = strings.ToLower(term), strings.ToLower(value)
	if exact, ok := strings.CutPrefix(term, exactPrefix); ok {
		return exact == value
	}
	if !strings.ContainsAny(term, "*?") {
		return strings.Contains(value, term)
	}
	if globMatches(term, value) {
		return true
	}
	for i := 0; i < len(value); i++ {
		if strings.IndexByte("-/_.: ", value[i]) >= 0 && globMatches(term, value[i+1:]) {
			return true
		}
	}
	return false
}

func globMatches(pattern, text string) bool {
	var starPattern, starText string
	for text != "" {
		switch {
		case strings.HasPrefix(pattern, "*"):
			pattern = strings.TrimLeft(pattern, "*")
			if pattern == "" {
				return true
			}
			starPattern, starText = pattern, text
		default:
			p, pn := utf8.DecodeRuneInString(pattern)
			v, vn := utf8.DecodeRuneInString(text)
			if pn > 0 && (p == '?' || p == v) {
				pattern, text = pattern[pn:], text[vn:]
				continue
			}
			if starText == "" {
				return false
			}
			// Only the most recent star needs to expand on a mismatch.
			_, n := utf8.DecodeRuneInString(starText)
			starText = starText[n:]
			pattern, text = starPattern, starText
		}
	}
	return strings.Trim(pattern, "*") == ""
}

// listMatches applies one name list: when it has terms to include, one must
// match; no excluding term may match.
func listMatches(terms []string, matches func(text string) bool) bool {
	included, wanted := false, false
	for _, term := range terms {
		excluded, text := signed(term)
		switch {
		case excluded && matches(text):
			return false
		case !excluded:
			wanted = true
			included = included || matches(text)
		}
	}
	return included || !wanted
}

func matchesValue(value string) func(string) bool {
	return func(term string) bool { return termMatches(term, value) }
}

// Match reports whether an event is selected by the filter's dimensions:
// everything except the period and the row thresholds.
func (f Filter) Match(e Event) bool { return f.MatchWith(e, nil) }

// MatchWith is Match with account terms also tried against the account's
// label; labelOf maps Account.Key to Account.Label and may be nil.
func (f Filter) MatchWith(e Event, labelOf func(key string) string) bool {
	label := ""
	if labelOf != nil && e.Account != "" {
		label = labelOf(e.Account)
	}
	account := func(term string) bool {
		return termMatches(term, e.Account) || label != "" && termMatches(term, label)
	}
	harness := func(term string) bool {
		if strings.Contains(term, "/") {
			return termMatches(term, e.Harness+"/"+string(e.Surface))
		}
		return termMatches(term, e.Harness)
	}
	switch {
	case !listMatches(f.Providers, matchesValue(e.Provider)),
		!listMatches(f.Accounts, account),
		!listMatches(f.Models, matchesValue(e.Model)),
		!listMatches(f.Harnesses, harness),
		!listMatches(f.Projects, matchesValue(e.Project)),
		!listMatches(f.Sessions, matchesValue(e.Session)),
		len(f.Billing) > 0 && !containsBilling(f.Billing, e.Billing),
		f.HasSubagent && f.Subagent != e.Subagent:
		return false
	}
	for _, term := range f.Any {
		anywhere := func(text string) bool {
			return termMatches(text, e.Provider) || account(text) || termMatches(text, e.Model) ||
				termMatches(text, e.Harness) || termMatches(text, e.Project)
		}
		excluded, text := signed(term)
		if anywhere(text) == excluded {
			return false
		}
	}
	return true
}

// Allows reports whether a value of a name dimension is selected by the
// filter's terms for it: true when the filter has none, so a row that did not
// come from the events can tell whether to show itself. Dimensions without
// name terms allow everything.
func (f Filter) Allows(d Dimension, value string) bool {
	terms := map[Dimension][]string{DimProvider: f.Providers, DimAccount: f.Accounts, DimModel: f.Models,
		DimHarness: f.Harnesses, DimProject: f.Projects, DimSession: f.Sessions}[d]
	return listMatches(terms, matchesValue(value))
}

func containsBilling(list []Billing, want Billing) bool {
	for _, have := range list {
		if have == want {
			return true
		}
	}
	return false
}

// KeepRow reports whether a breakdown row passes the cost and token
// thresholds. A minimum written with > or >= is the same inclusive bound.
func (f Filter) KeepRow(r Row) bool {
	return (f.MinCost == 0 || r.Cost >= f.MinCost) && (f.MaxCost == 0 || r.Cost <= f.MaxCost) &&
		(f.MinTokens == 0 || r.Tokens() >= f.MinTokens) && (f.MaxTokens == 0 || r.Tokens() <= f.MaxTokens)
}

// EffectiveRange is the range the filter covers: RangeToday when unset.
func (f Filter) EffectiveRange() Range {
	if f.Range == "" {
		return RangeToday
	}
	return f.Range
}

// IsZero reports whether the filter selects everything in the default period.
func (f Filter) IsZero() bool { return f.String() == "" }

// Period is the span the filter's period covers at now: local calendar days
// for a range, overridden by Since and Until (Until alone reaches back to the start of the data). end is now unless Until is set;
// start is the zero time for all time.
func (f Filter) Period(now time.Time) (start, end time.Time) {
	end = now
	if !f.Until.IsZero() {
		end = f.Until
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// An until date alone means everything up to it, not just that day's span.
	if days := f.EffectiveRange().Days(); days > 0 && (f.Range != "" || f.Until.IsZero()) {
		start = midnight.AddDate(0, 0, 1-days)
	}
	if !f.Since.IsZero() {
		start = f.Since
	}
	return start, end
}

// Contains reports whether t lies in the filter's period at now. Events after
// now count unless Until is set, as a clock a little ahead should not hide them.
func (f Filter) Contains(t, now time.Time) bool { return f.PeriodTest(now)(t) }

// PeriodTest is Contains for many times at one now: the period is worked out once.
func (f Filter) PeriodTest(now time.Time) func(t time.Time) bool {
	start, end := f.Period(now)
	untilSet := !f.Until.IsZero()
	return func(t time.Time) bool { return !t.Before(start) && (!untilSet || !t.After(end)) }
}

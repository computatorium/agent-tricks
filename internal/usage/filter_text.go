package usage

import (
	"fmt"
	"regexp"
	"strings"

	"agenttricks/internal/enum"
)

// Dimension is one thing a filter can say something about.
type Dimension string

const (
	DimProvider Dimension = "provider"
	DimAccount  Dimension = "account"
	DimModel    Dimension = "model"
	DimHarness  Dimension = "harness"
	DimProject  Dimension = "project"
	DimSession  Dimension = "session"
	DimBilling  Dimension = "billing"
	DimSubagent Dimension = "subagent"
	DimRange    Dimension = "range"
	DimSince    Dimension = "since"
	DimUntil    Dimension = "until"
	DimCost     Dimension = "cost"
	DimTokens   Dimension = "tokens"
)

type dimensionInfo struct {
	name    Dimension
	aliases []string
	summary string
	example string
}

// dimensionTable is the one list help, completion and the docs derive from.
var dimensionTable = []dimensionInfo{
	{DimProvider, nil, "who made the model: anthropic, openai, google", "provider:anthropic,openai"},
	{DimAccount, nil, "the login or API key, by key or label", "account:work"},
	{DimModel, nil, "the model name; * and ? are wildcards", "model:opus*"},
	{DimHarness, []string{"tool"}, "the coding tool, or tool/surface", "harness:claude/cli"},
	{DimProject, nil, "the project directory a session ran in", "project:ax"},
	{DimSession, nil, "a session ID", "session:3f2a"},
	{DimBilling, nil, "who pays: subscription, metered, free, unknown", "billing:subscription"},
	{DimSubagent, nil, "only subagent requests (yes) or only main-thread ones (no)", "subagent:no"},
	{DimRange, []string{"period"}, "the period: today, 7d, 30d or all", "range:7d"},
	{DimSince, nil, "start of the period, a date", "since:2026-11-01"},
	{DimUntil, nil, "end of the period, a date", "until:2026-11-30"},
	{DimCost, nil, "keep rows by cost in dollars, with < or >", "cost>1"},
	{DimTokens, nil, "keep rows by token count; k and M suffixes work", "tokens>100k"},
}

// Dimensions lists every dimension in display order.
func Dimensions() []Dimension {
	names := make([]Dimension, len(dimensionTable))
	for i, info := range dimensionTable {
		names[i] = info.name
	}
	return names
}

// ParseDimension parses a dimension name or alias (tool is harness, period is range).
func ParseDimension(text string) (Dimension, error) {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, info := range dimensionTable {
		for _, alias := range info.aliases {
			if alias == lower {
				return info.name, nil
			}
		}
	}
	return enum.Parse("filter dimension", text, Dimensions())
}

func (d Dimension) info() dimensionInfo {
	for _, info := range dimensionTable {
		if info.name == d {
			return info
		}
	}
	return dimensionInfo{}
}

// Summary is a one-line description of the dimension.
func (d Dimension) Summary() string { return d.info().summary }

// Example is a valid filter term for the dimension.
func (d Dimension) Example() string { return d.info().example }

// Aliases lists the other names the dimension answers to.
func (d Dimension) Aliases() []string { return d.info().aliases }

var thresholdTerm = regexp.MustCompile(`(?i)^(cost|tokens)(>=|<=|>|<)(.+)$`)

// ParseFilter reads a filter from space-separated terms:
//
//	provider:anthropic,openai   alternatives are separated by commas
//	!model:haiku* or -model:x   a ! or - prefix excludes
//	today 7d 30d all            the period; since:DATE and until:DATE set its ends
//	cost>1 tokens<2M            keep rows above or below a bound
//	any other word              must match a provider, account, model, harness or project
//
// Quote a value that holds spaces: project:"my project". A value starting with
// = must match exactly: model:=gpt-5 does not find gpt-5-mini.
func ParseFilter(text string) (Filter, error) {
	var f Filter
	terms, err := splitTerms(text)
	if err != nil {
		return Filter{}, err
	}
	for _, term := range terms {
		if err := f.apply(term); err != nil {
			return Filter{}, err
		}
	}
	return f, nil
}

// quotedComma stands for a comma typed inside quotes while a term is being
// read, so that it is not taken for the separator of alternatives. It is a
// private-use rune and is turned back into a comma before a value is stored.
const quotedComma = '\uE000'

func restoreCommas(text string) string {
	return strings.ReplaceAll(text, string(quotedComma), ",")
}

// splitTerms splits on spaces outside double quotes and drops the quotes.
// Inside quotes a comma is part of the value and a backslash makes the next
// character literal, so \" is a quote.
func splitTerms(text string) ([]string, error) {
	var terms []string
	var current strings.Builder
	quoted, started, escaped := false, false, false
	for _, r := range text {
		switch {
		case escaped:
			current.WriteRune(r)
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted, started = !quoted, true
		case r == ',' && quoted:
			current.WriteRune(quotedComma)
		case (r == ' ' || r == '\t' || r == '\n') && !quoted:
			if started {
				terms = append(terms, current.String())
				current.Reset()
				started = false
			}
		default:
			current.WriteRune(r)
			started = true
		}
	}
	if quoted {
		return nil, fmt.Errorf("bad filter %q: a quote is not closed (for example project:\"my project\")", text)
	}
	if started {
		terms = append(terms, current.String())
	}
	return terms, nil
}

func termError(term string, dimension Dimension, why string) error {
	return fmt.Errorf("bad filter term %q: %s (for example %s)", term, why, dimension.Example())
}

// apply adds one term. A period or subagent term that repeats an earlier one
// is a conflict; name terms add alternatives.
func (f *Filter) apply(term string) error {
	if match := thresholdTerm.FindStringSubmatch(term); match != nil {
		dimension, _ := ParseDimension(match[1])
		if err := f.setThreshold(dimension, match[2], match[3]); err != nil {
			return termError(term, dimension, err.Error())
		}
		return nil
	}
	excluded, body := signed(term)
	key, value, found := strings.Cut(body, ":")
	if !found {
		return f.applyBare(restoreCommas(term), excluded, restoreCommas(body))
	}
	dimension, err := ParseDimension(key)
	if err != nil {
		return fmt.Errorf("bad filter term %q: unknown dimension %q (use %s, for example provider:anthropic)",
			term, key, enum.Join(Dimensions(), ", "))
	}
	if f.isSet(dimension) && f.isSingle(dimension) {
		return termError(term, dimension, fmt.Sprintf("%s is given twice", dimension))
	}
	if err := f.set(dimension, value, excluded, false); err != nil {
		return termError(term, dimension, err.Error())
	}
	return nil
}

func (f *Filter) applyBare(term string, excluded bool, word string) error {
	if r, err := ParseRange(word); err == nil {
		switch {
		case excluded:
			return termError(term, DimRange, "a period cannot be excluded")
		case f.Range != "":
			return termError(term, DimRange, "two periods are given")
		}
		f.Range = r
		return nil
	}
	if word == "" {
		return fmt.Errorf("bad filter term %q: nothing to match (for example model:opus*)", term)
	}
	if excluded {
		word = "!" + word
	}
	f.Any = append(f.Any, word)
	return nil
}

func (f *Filter) isSingle(d Dimension) bool {
	return d == DimRange || d == DimSince || d == DimUntil || d == DimSubagent
}

func (f *Filter) isSet(d Dimension) bool {
	switch d {
	case DimRange:
		return f.Range != ""
	case DimSince:
		return !f.Since.IsZero()
	case DimUntil:
		return !f.Until.IsZero()
	case DimSubagent:
		return f.HasSubagent
	}
	return false
}

// list is the name list a dimension filters, nil for the others.
func (f *Filter) list(d Dimension) *[]string {
	switch d {
	case DimProvider:
		return &f.Providers
	case DimAccount:
		return &f.Accounts
	case DimModel:
		return &f.Models
	case DimHarness:
		return &f.Harnesses
	case DimProject:
		return &f.Projects
	case DimSession:
		return &f.Sessions
	}
	return nil
}

package app

import (
	"fmt"
	"strings"

	"agenttricks/internal/settings"
	"agenttricks/internal/usage"
)

// reservedFlag marks a dimension whose flag name another option already
// owns: --project is the shared option that selects the project directory,
// so that dimension is written as --filter project:NAME.
const reservedFlag = ""

// FlagFor is the command-line flag that sets a filter dimension, or "" when
// the dimension has none. Thresholds are minimums: --min-cost, --min-tokens.
func FlagFor(d usage.Dimension) string {
	switch d {
	case usage.DimProject, usage.DimRange:
		return reservedFlag
	case usage.DimCost, usage.DimTokens:
		return "min-" + string(d)
	}
	return string(d)
}

// BuildFilter folds the usage.range and usage.filter settings and the filter
// flags into one filter. --filter replaces the usage.filter setting; the
// dimension flags then replace what the filter says about their dimension;
// --range wins over a range written in the filter text.
func BuildFilter(cfg settings.Config, flags map[string]string) (usage.Filter, error) {
	text := cfg.Option("usage.filter")
	if given, ok := flags["filter"]; ok {
		text = given
	}
	filter, err := usage.ParseFilter(text)
	if err != nil {
		return usage.Filter{}, err
	}
	rangeText := flags["range"]
	if rangeText == "" && filter.Range == "" {
		rangeText = cfg.Option("usage.range")
	}
	if rangeText != "" {
		if filter.Range, err = usage.ParseRange(rangeText); err != nil {
			return usage.Filter{}, err
		}
	}
	for _, d := range usage.Dimensions() {
		name := FlagFor(d)
		value, ok := flags[name]
		if name == "" || !ok {
			continue
		}
		if (d == usage.DimCost || d == usage.DimTokens) && !strings.HasPrefix(value, "<") && !strings.HasPrefix(value, ">") {
			value = ">=" + value
		}
		if err := filter.Set(string(d), value); err != nil {
			return usage.Filter{}, fmt.Errorf("--%s: %w", name, err)
		}
	}
	return filter, nil
}

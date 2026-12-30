package usage

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Set replaces what the filter says about one dimension with value, in the
// syntax of a term's value: "anthropic,openai", "!haiku*", "7d", ">1" or
// "2026-11-01". An empty value clears the dimension.
func (f *Filter) Set(dimension, value string) error {
	d, err := ParseDimension(dimension)
	if err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		f.Clear(d)
		return nil
	}
	excluded, body := signed(strings.TrimSpace(value))
	if d == DimCost || d == DimTokens {
		return f.setThresholdText(d, strings.TrimSpace(value))
	}
	if err := f.set(d, body, excluded, true); err != nil {
		return fmt.Errorf("set filter %s to %q: %w (for example %s)", d, value, err, d.Example())
	}
	return nil
}

// SetExact replaces what the filter says about one dimension with the single
// value that equals value, whatever characters it holds. Dimensions that are
// not name lists are set as Set does.
func (f *Filter) SetExact(dimension, value string) error {
	d, err := ParseDimension(dimension)
	if err != nil {
		return err
	}
	list := f.list(d)
	if list == nil || strings.TrimSpace(value) == "" {
		return f.Set(dimension, value)
	}
	*list = []string{exactPrefix + value}
	return nil
}

// Exact returns a single literal selection. Patterns and compound filters
// must remain in the free-text query.
func (f Filter) Exact(d Dimension) string {
	list := f.list(d)
	if list != nil && len(*list) == 1 {
		if value, ok := strings.CutPrefix((*list)[0], exactPrefix); ok {
			return value
		}
	}
	return ""
}

// Clear removes what the filter says about one dimension.
func (f *Filter) Clear(dimension Dimension) {
	if list := f.list(dimension); list != nil {
		*list = nil
		return
	}
	switch dimension {
	case DimBilling:
		f.Billing = nil
	case DimSubagent:
		f.Subagent, f.HasSubagent = false, false
	case DimRange:
		f.Range = ""
	case DimSince:
		f.Since = time.Time{}
	case DimUntil:
		f.Until = time.Time{}
	case DimCost:
		f.MinCost, f.MaxCost = 0, 0
	case DimTokens:
		f.MinTokens, f.MaxTokens = 0, 0
	}
}

func dateBound(date string, end bool) (time.Time, error) {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return time.Time{}, err
	}
	if end {
		day = day.AddDate(0, 0, 1)
	}
	y, m, d := day.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	if midnight.Format(time.DateOnly) != day.Format(time.DateOnly) {
		// When a clock jumps over midnight, Go can choose the old offset
		// and land on the previous date. Its zone ends at the day boundary.
		_, next := midnight.ZoneBounds()
		if !next.IsZero() && next.After(midnight) {
			midnight = next
		}
	}
	if end {
		midnight = midnight.Add(-time.Nanosecond)
	}
	return midnight, nil
}

func (f *Filter) setThresholdText(d Dimension, value string) error {
	for _, operator := range []string{">=", "<=", ">", "<"} {
		if bound, ok := strings.CutPrefix(value, operator); ok {
			if err := f.setThreshold(d, operator, bound); err != nil {
				return fmt.Errorf("set filter %s to %q: %w (for example %s)", d, value, err, d.Example())
			}
			return nil
		}
	}
	return fmt.Errorf("set filter %s to %q: start with > or < (for example %s)", d, value, d.Example())
}

// set stores one dimension's value. replace says whether a list is replaced
// or extended.
func (f *Filter) set(d Dimension, value string, excluded, replace bool) error {
	if list := f.list(d); list != nil {
		items, err := nameItems(value, excluded)
		if err != nil {
			return err
		}
		if replace {
			*list = nil
		}
		*list = append(*list, items...)
		return nil
	}
	switch d {
	case DimBilling:
		return f.setBilling(value, excluded, replace)
	case DimSubagent:
		return f.setSubagent(value, excluded)
	case DimRange:
		r, err := ParseRange(value)
		if err != nil || excluded {
			return fmt.Errorf("use today, 7d, 30d or all")
		}
		f.Range = r
	case DimSince, DimUntil:
		return f.setDate(d, value, excluded)
	default:
		return fmt.Errorf("use %s>1 or %s<1", d, d)
	}
	return nil
}

// nameItems splits a comma list. Items keep their own ! or - prefix; excluded
// marks the items that have none.
func nameItems(value string, excluded bool) ([]string, error) {
	var items []string
	for part := range strings.SplitSeq(value, ",") {
		part = restoreCommas(strings.TrimSpace(part))
		if part == "" {
			continue
		}
		if own, text := signed(part); own {
			part = "!" + text
		} else if excluded {
			part = "!" + part
		}
		items = append(items, part)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("give at least one name")
	}
	return items, nil
}

func (f *Filter) setBilling(value string, excluded, replace bool) error {
	items, err := nameItems(value, excluded)
	if err != nil {
		return err
	}
	var wanted, unwanted []Billing
	for _, item := range items {
		skip, text := signed(item)
		kind, err := ParseBilling(text)
		if err != nil {
			return err
		}
		if skip {
			unwanted = append(unwanted, kind)
		} else {
			wanted = append(wanted, kind)
		}
	}
	if len(wanted) == 0 {
		wanted = Billings()
	}
	if !replace {
		wanted = append(f.Billing, wanted...)
	}
	f.Billing = nil
	for _, kind := range Billings() {
		if containsBilling(wanted, kind) && !containsBilling(unwanted, kind) {
			f.Billing = append(f.Billing, kind)
		}
	}
	return nil
}

func (f *Filter) setSubagent(value string, excluded bool) error {
	var yes bool
	switch strings.ToLower(value) {
	case "yes", "true", "only":
		yes = true
	case "no", "false", "main":
	default:
		return fmt.Errorf("use yes or no")
	}
	f.Subagent, f.HasSubagent = yes != excluded, true
	return nil
}

// setDate reads a date in local time or an RFC 3339 time. An until date
// covers that whole day.
func (f *Filter) setDate(d Dimension, value string, excluded bool) error {
	if excluded {
		return fmt.Errorf("a date cannot be excluded")
	}
	when, err := dateBound(value, d == DimUntil)
	if err != nil {
		if when, err = time.Parse(time.RFC3339, value); err != nil {
			return fmt.Errorf("use a date such as 2026-11-01")
		}
	}
	if d == DimSince {
		f.Since = when
	} else {
		f.Until = when
	}
	return nil
}

func (f *Filter) setThreshold(d Dimension, operator, text string) error {
	upper := strings.HasPrefix(operator, "<")
	if d == DimCost {
		amount, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(text), "$"), 64)
		if err != nil || amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
			return fmt.Errorf("use a dollar amount")
		}
		if upper {
			f.MaxCost = amount
		} else {
			f.MinCost = amount
		}
		return nil
	}
	count, err := parseTokenCount(text)
	if err != nil {
		return err
	}
	if upper {
		f.MaxTokens = count
	} else {
		f.MinTokens = count
	}
	return nil
}

func parseTokenCount(text string) (int64, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	scale := 1.0
	switch {
	case strings.HasSuffix(text, "k"):
		scale, text = 1e3, strings.TrimSuffix(text, "k")
	case strings.HasSuffix(text, "m"):
		scale, text = 1e6, strings.TrimSuffix(text, "m")
	}
	count, err := strconv.ParseFloat(text, 64)
	if err != nil || count < 0 || math.IsNaN(count) || count*scale > math.MaxInt32*1e6 {
		return 0, fmt.Errorf("use a token count such as 100k or 2M")
	}
	return int64(count*scale + 0.5), nil
}

package settings

import (
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/failure"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is the type of a registered setting.
type Kind string

const (
	KindEnum     Kind = "enum"     // exactly one of Values
	KindList     Kind = "list"     // comma-separated members of Values
	KindBool     Kind = "bool"     // true or false
	KindInt      Kind = "int"      // integer; Values[0], when present, is the minimum (default 0), Values[1] the maximum
	KindDuration Kind = "duration" // Go duration such as 90s, 10m, 12h
	KindLayout   Kind = "layout"   // ordered dashboard widget placements
	KindText     Kind = "text"     // free text; Values holds hints for the accepted forms
)

// Spec defines one setting: where it belongs, what it accepts and what it
// means (CLAUDE.md R11). Validation, listings and docs all derive from it.
type Spec struct {
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Kind     Kind     `json:"kind"`
	Values   []string `json:"values,omitempty"`
	Default  string   `json:"default"`
	Meaning  string   `json:"meaning"`
}

// Specs returns every registered setting, grouped by category in the order the
// categories are listed here. Each group lives in its own keys_*.go file so
// feature owners can add settings without editing a shared list.
func Specs() []Spec {
	return slices.Concat(outputKeys, planKeys(), modelKeys, awakeKeys, notifyKeys, hookKeys, resetKeys, usageKeys, accountKeys, researchKeys)
}

// Lookup finds a registered setting by name. Families of settings are
// registered once under a pattern, so "role.builder.model" finds
// "role.ROLE.model" and "feature.review" finds "feature.NAME".
func Lookup(name string) (Spec, bool) {
	pattern := patternName(name)
	for _, spec := range Specs() {
		if spec.Name == name || spec.Name == pattern {
			return spec, true
		}
	}
	return Spec{}, false
}

// patternName maps a concrete key of a named family to its registered pattern.
func patternName(key string) string {
	group, rest, ok := strings.Cut(key, ".")
	if !ok {
		return key
	}
	if _, named := families[group]; !named {
		return key
	}
	if group == "role" {
		if _, field, ok := strings.Cut(rest, "."); ok {
			return "role.ROLE." + field
		}
		return key
	}
	return group + ".NAME"
}

// Group is the settings of one category, in registry order.
type Group struct {
	Category string `json:"category"`
	Specs    []Spec `json:"settings"`
}

// Groups returns every registered setting grouped by category, in the order the
// categories first appear in the registry. `ax config keys` lists these.
func Groups() []Group {
	var groups []Group
	for _, spec := range Specs() {
		i := slices.IndexFunc(groups, func(g Group) bool { return g.Category == spec.Category })
		if i < 0 {
			groups = append(groups, Group{Category: spec.Category})
			i = len(groups) - 1
		}
		groups[i].Specs = append(groups[i].Specs, spec)
	}
	return groups
}

// Accepts describes the accepted values in one line.
func (s Spec) Accepts() string {
	switch s.Kind {
	case KindEnum:
		return strings.Join(s.Values, " | ")
	case KindList:
		return "any of " + strings.Join(s.Values, ", ")
	case KindBool:
		return "true | false"
	case KindInt:
		if max, ok := s.maximum(); ok {
			return fmt.Sprintf("integer %d to %d", s.minimum(), max)
		}
		return fmt.Sprintf("integer >= %d", s.minimum())
	case KindDuration:
		return "duration such as 90s, 10m, 12h"
	case KindLayout:
		return "comma-separated widget:size entries, ! hides a widget, empty restores defaults"
	}
	if len(s.Values) > 0 {
		return strings.Join(s.Values, ", ")
	}
	return "text"
}

func (s Spec) minimum() int {
	if len(s.Values) > 0 {
		if n, err := strconv.Atoi(s.Values[0]); err == nil {
			return n
		}
	}
	return 0
}

// maximum is the optional upper bound, held in Values[1].
func (s Spec) maximum() (int, bool) {
	if len(s.Values) > 1 {
		if n, err := strconv.Atoi(s.Values[1]); err == nil {
			return n, true
		}
	}
	return 0, false
}

// Normalize trims value and puts it in the form Check and storage expect:
// enums and lists lower case, booleans as true or false (yes, no, on, off, 1
// and 0 are accepted), and a JSON array as a comma-separated list.
func (s Spec) Normalize(value string) (string, error) {
	value = strings.TrimSpace(value)
	switch s.Kind {
	case KindEnum:
		return strings.ToLower(value), nil
	case KindBool:
		enabled, err := settingBool(s.Name, value)
		return strconv.FormatBool(enabled), err
	case KindInt:
		// Leading zeros ("007") are not valid TOML integers; store the number.
		// A value that is not an integer is left for Check to reject.
		if n, err := strconv.Atoi(value); err == nil {
			return strconv.Itoa(n), nil
		}
	case KindList:
		if strings.HasPrefix(value, "[") {
			var members []string
			if err := json.Unmarshal([]byte(value), &members); err != nil {
				return "", fmt.Errorf("%s: invalid list: %w", s.Name, err)
			}
			for _, member := range members {
				if strings.Contains(member, ",") {
					return "", failure.UnknownValue(s.Name, member, s.Values)
				}
			}
			value = strings.Join(members, ",")
		}
		return strings.Join(splitList(strings.ToLower(value)), ","), nil
	case KindLayout:
		if value != "" {
			entries, err := layout.Parse(value)
			if err != nil {
				return "", err
			}
			return entries.String(), nil
		}
	}
	return value, nil
}

// Check reports whether value is acceptable for the setting.
func (s Spec) Check(value string) error {
	switch s.Kind {
	case KindLayout:
		_, err := layout.Parse(value)
		return err
	case KindEnum:
		if !slices.Contains(s.Values, value) {
			return failure.UnknownValue(s.Name, value, s.Values)
		}
	case KindList:
		for _, member := range splitList(value) {
			if !slices.Contains(s.Values, member) {
				return failure.UnknownValue(s.Name, member, s.Values)
			}
		}
	case KindBool:
		if value != "true" && value != "false" {
			return failure.UnknownValue(s.Name, value, []string{"true", "false"})
		}
	case KindInt:
		n, err := strconv.Atoi(value)
		if err != nil || n < s.minimum() {
			return failure.Newf(fmt.Sprintf("cannot set %s to %q", s.Name, value), "it takes a whole number of %d or more", s.minimum()).Misuse()
		}
		if max, ok := s.maximum(); ok && n > max {
			return failure.Newf(fmt.Sprintf("cannot set %s to %q", s.Name, value), "it takes a whole number from %d to %d", s.minimum(), max).Misuse()
		}
	case KindDuration:
		if d, err := time.ParseDuration(value); err != nil || d < 0 {
			return failure.New(fmt.Sprintf("cannot set %s to %q", s.Name, value), "it takes a duration such as 90s, 10m or 12h").Misuse()
		}
	}
	return nil
}

// Option returns a registered setting's value, or its default when unset. An
// unregistered name yields "".
func (c Config) Option(name string) string {
	if value, ok := c.Options[name]; ok {
		return value
	}
	spec, _ := Lookup(name)
	return spec.Default
}

// OptionList returns a list setting's members.
func (c Config) OptionList(name string) []string { return splitList(c.Option(name)) }

// OptionDuration returns a duration setting's value. Registered defaults always
// parse, and Check guards stored values, so a failure here means zero.
func (c Config) OptionDuration(name string) time.Duration {
	d, _ := time.ParseDuration(c.Option(name))
	return d
}

// OptionInt returns an integer setting's value.
func (c Config) OptionInt(name string) int {
	n, _ := strconv.Atoi(c.Option(name))
	return n
}

func splitList(value string) []string {
	var members []string
	for member := range strings.SplitSeq(value, ",") {
		if member = strings.TrimSpace(member); member != "" {
			members = append(members, member)
		}
	}
	return members
}

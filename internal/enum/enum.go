// Package enum parses finite option values so every enum in ax reports a bad
// value the same way: by naming the values that are valid.
package enum

import (
	"strings"

	"agenttricks/internal/failure"
)

// Parse returns the member of values that text names, ignoring case and
// surrounding space. kind names the option in the error.
func Parse[T ~string](kind, text string, values []T) (T, error) {
	want := strings.ToLower(strings.TrimSpace(text))
	for _, value := range values {
		if string(value) == want {
			return value, nil
		}
	}
	var zero T
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = string(value)
	}
	return zero, failure.UnknownValue(kind, strings.TrimSpace(text), names)
}

// ParseList parses a comma-separated list of members. An empty text is an
// empty list. Repeated members are kept once, in first-seen order.
func ParseList[T ~string](kind, text string, values []T) ([]T, error) {
	var list []T
	for part := range strings.SplitSeq(text, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		value, err := Parse(kind, part, values)
		if err != nil {
			return nil, err
		}
		if !contains(list, value) {
			list = append(list, value)
		}
	}
	return list, nil
}

// Join writes values separated by sep.
func Join[T ~string](values []T, sep string) string {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = string(value)
	}
	return strings.Join(names, sep)
}

func contains[T ~string](list []T, value T) bool {
	for _, have := range list {
		if have == value {
			return true
		}
	}
	return false
}

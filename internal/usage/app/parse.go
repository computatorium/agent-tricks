package app

import (
	"agenttricks/internal/failure"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/usage/logs"
	"agenttricks/internal/usage/provider"
)

// isVariableName reports whether text is a valid environment variable name.
func isVariableName(text string) bool {
	for i, r := range text {
		letter := r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return text != ""
}

// ParseDirs reads usage.dirs: harness=PATH pairs separated by commas. Each
// path is another data directory the harness is read from.
func ParseDirs(text string) (map[string][]string, error) {
	var harnesses []string
	for _, a := range logs.Adapters() {
		harnesses = append(harnesses, a.ID)
	}
	dirs := map[string][]string{}
	err := eachPair("usage.dirs", "harness=PATH", text, func(name, value string) error {
		if !slices.Contains(harnesses, strings.ToLower(name)) {
			return failure.UnknownValue("harness", name, harnesses)
		}
		dirs[strings.ToLower(name)] = append(dirs[strings.ToLower(name)], value)
		return nil
	})
	return dirs, err
}

// ParseKeys reads usage.keys: provider=NAME pairs separated by commas, where
// NAME is an environment variable that holds an API key. Errors never repeat
// the value, which might be a key pasted by mistake.
func ParseKeys(text string) (map[string][]string, error) {
	var providers []string
	for _, info := range provider.All() {
		providers = append(providers, info.ID)
	}
	keys := map[string][]string{}
	err := eachPair("usage.keys", "provider=VARIABLE", text, func(name, value string) error {
		if !slices.Contains(providers, strings.ToLower(name)) {
			return failure.UnknownValue("provider", name, providers)
		}
		if !isVariableName(value) {
			return fmt.Errorf("the part after = for %s must be the name of an environment variable, not a key", name)
		}
		keys[strings.ToLower(name)] = append(keys[strings.ToLower(name)], value)
		return nil
	})
	return keys, err
}

// eachPair calls handle for every name=value entry of a comma-separated list.
func eachPair(setting, form, text string, handle func(name, value string) error) error {
	for i, entry := range strings.Split(text, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		name, value, ok := strings.Cut(entry, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || value == "" {
			return fmt.Errorf("%s: entry %d is not in the form %s", setting, i+1, form)
		}
		if err := handle(name, value); err != nil {
			return fmt.Errorf("%s: %w", setting, err)
		}
	}
	return nil
}

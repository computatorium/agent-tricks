package report

import (
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

// fallbackColors colour providers the registry does not know, picked from the
// provider's ID so a provider keeps its colour between runs.
var fallbackColors = [...]string{"#7aa2f7", "#e0af68", "#bb9af7", "#7dcfff", "#f7768e"}

// ProviderName is the provider's name as its owner writes it; an unknown
// provider keeps its ID.
func ProviderName(id string) string {
	if info, ok := provider.Lookup(id); ok && info.Name != "" {
		return info.Name
	}
	return id
}

// ProviderColor is the provider's brand colour as #rrggbb.
func ProviderColor(id string) string {
	if info, ok := provider.Lookup(id); ok && info.Color != "" {
		return info.Color
	}
	sum := 0
	for _, r := range id {
		sum += int(r)
	}
	return fallbackColors[sum%len(fallbackColors)]
}

// HarnessName is the harness's name from the snapshot's status list; an
// unknown harness keeps its ID.
func HarnessName(s usage.Snapshot, id string) string {
	for _, h := range s.Harnesses {
		if h.ID == id && h.Name != "" {
			return h.Name
		}
	}
	return id
}

// AccountLabel is what a person would call an account: its label, else its
// key. The empty key collects requests whose account is not known.
func AccountLabel(s usage.Snapshot, key string) string {
	if key == "" {
		return "unknown account"
	}
	for _, a := range s.Accounts {
		if a.Key == key && a.Display() != "" {
			return Clean(a.Display())
		}
	}
	return Clean(key)
}

package usage

import (
	"maps"
	"slices"
)

// Keep the usual single row until a second provider uses the same model ID.
// The combined row is still what a filter by model alone selects.
func (s *Stats) addModel(e Event, cost float64, priced Priced) {
	row := s.Models[e.Model]
	split := s.modelSplits[e.Model]
	if split == nil && row.Requests > 0 && row.Provider != e.Provider {
		if s.modelSplits == nil {
			s.modelSplits = make(map[string]map[string]Row)
		}
		split = map[string]Row{row.Provider: row}
		s.modelSplits[e.Model] = split
	}
	if split != nil {
		split[e.Provider] = split[e.Provider].addWithProvider(e, cost, priced)
	}
	s.Models[e.Model] = row.addWithProvider(e, cost, priced)
}

// ModelsFor returns only the given provider's share of each model's usage.
func (s Stats) ModelsFor(provider string) map[string]Row {
	out := make(map[string]Row)
	for name, row := range s.Models {
		if split := s.modelSplits[name]; split != nil {
			if part, ok := split[provider]; ok {
				out[name] = part
			}
		} else if row.Provider == provider {
			out[name] = row
		}
	}
	return out
}

// ModelProviders lists the providers contributing to a model's totals.
func (s Stats) ModelProviders(model string) []string {
	if split := s.modelSplits[model]; split != nil {
		return slices.Sorted(maps.Keys(split))
	}
	if row, ok := s.Models[model]; ok {
		return []string{row.Provider}
	}
	return nil
}

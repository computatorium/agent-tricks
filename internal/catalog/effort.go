package catalog

import "agenttricks/internal/enum"

// Effort is a portable reasoning effort. Each model maps it to its own native
// setting (Model.Efforts).
type Effort string

const (
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
	EffortXHigh  Effort = "xhigh"
)

// efforts runs from least to most; position is the effort's rank.
var efforts = [...]Effort{EffortLow, EffortMedium, EffortHigh, EffortXHigh}

// Efforts lists every effort, lowest first.
func Efforts() []Effort { return efforts[:] }

// EffortNames lists every effort's name, lowest first, for settings and docs.
func EffortNames() []string {
	names := make([]string, len(efforts))
	for i, e := range efforts {
		names[i] = string(e)
	}
	return names
}

// ParseEffort accepts any case and surrounding space; the error lists the
// valid values.
func ParseEffort(text string) (Effort, error) {
	return enum.Parse("effort", text, Efforts())
}

// Rank is the effort's position, 0 for low, or -1 for an unknown value.
func (e Effort) Rank() int {
	for i, have := range efforts {
		if have == e {
			return i
		}
	}
	return -1
}

// paramReasoningEffort is the request parameter name used by endpoints that
// take a reasoning effort; seed data and inventory merging share it.
const paramReasoningEffort = "reasoning_effort"

// ApplyPublishedEfforts uses the feed's supported levels with the family's
// known request parameter. Never infer levels from the name of a new model
// or replace a harness-specific mapping for an existing model.
func (m *Model) ApplyPublishedEfforts(levels []string) {
	if len(levels) == 0 {
		return
	}
	m.Provider = providerID(m.Provider)
	parameter := ""
	for _, known := range catalogData().models {
		if known.Provider != m.Provider {
			continue
		}
		if known.ID == m.ID || known.OpenRouterID == m.ID {
			return
		}
		if m.Family != "" && known.Family == m.Family {
			parameter = known.EffortParameter
		}
	}
	if m.Route == "openrouter" {
		parameter = "reasoning.effort"
	}
	switch parameter {
	case "", "model", "thinking.type", "enable_thinking":
		return
	}
	if efforts := inventoryEfforts(levels); len(efforts) > 0 {
		m.Efforts, m.EffortParameter = efforts, parameter
	}
}

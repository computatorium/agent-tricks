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

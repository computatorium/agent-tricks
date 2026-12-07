package host

import (
	"slices"

	"agenttricks/internal/failure"
)

// Each harness accepts its own set of native reasoning efforts, wider than the portable ones.
var (
	claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	codexEfforts  = []string{"low", "medium", "high", "xhigh", "max", "ultra"}
	agyEfforts    = []string{"low", "medium", "high", "xhigh", "max"}
	piEfforts     = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
)

// checkEffort accepts no effort or one of the harness's efforts.
func checkEffort(harness, effort string, valid []string) error {
	if effort == "" || slices.Contains(valid, effort) {
		return nil
	}
	return failure.UnknownValue(harness+" reasoning effort", effort, valid)
}

// unsupportedProvider is a model route the harness cannot be told to use.
func unsupportedProvider(harness, provider, route string) *failure.Error {
	return failure.Newf("cannot select provider "+`"`+provider+`" in `+harness, "only the %s route is available", route).
		WithHint("leave the provider unset, or export the prompt with ax expand")
}

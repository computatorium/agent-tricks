package host

import (
	_ "embed"
	"fmt"
	"sync"

	"agenttricks/internal/bundle"
)

// Settings need the adapter's preferred selectors even on the hook path,
// where loading the catalog or inspecting a provider would be too expensive.
//
//go:embed defaults.json
var defaultData []byte

type roleModels struct {
	Heavy       string            `json:"heavy"`
	Light       string            `json:"light"`
	Budget      string            `json:"budget"`
	ByEffort    map[string]string `json:"by_effort"`
	FixedEffort bool              `json:"fixed_effort"`
}

var modelDefaults = sync.OnceValues(func() (map[string]roleModels, error) {
	var defaults map[string]roleModels
	if err := bundle.Decode("harness defaults", defaultData, &defaults); err != nil {
		return nil, err
	}
	for name, m := range defaults {
		if _, err := lookup(name); err != nil {
			return nil, err
		}
		if m.ByEffort != nil && (m.ByEffort["medium"] == "" || m.ByEffort["high"] == "") {
			return nil, fmt.Errorf("incomplete effort selections for %s", name)
		}
	}
	return defaults, nil
})

// BudgetEffort is the effort the budget profile gives a builder in a harness,
// or "" where it must not set one.
func BudgetEffort(name string) string {
	defaults, err := modelDefaults()
	if err != nil || defaults[name].FixedEffort {
		return ""
	}
	return "low"
}

// DefaultModel returns an adapter's preferred selector, or "" for the catalog.
// heavy marks a role that judges work. budget marks a builder on a budget.
func DefaultModel(name string, heavy bool, effort string, budget bool) (model string, budgetChoice bool) {
	defaults, err := modelDefaults()
	if err != nil {
		return "", false
	}
	m := defaults[name]
	if budget && m.Budget != "" {
		return m.Budget, true
	}
	if m.ByEffort != nil {
		if id := m.ByEffort[effort]; id != "" {
			return id, budget && effort == "low"
		}
		if heavy {
			return m.ByEffort["high"], false
		}
		return m.ByEffort["medium"], false
	}
	if heavy && m.Heavy != "" {
		return m.Heavy, false
	}
	return m.Light, false
}

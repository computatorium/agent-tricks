package host_test

import (
	"testing"

	"agenttricks/internal/catalog"
	"agenttricks/internal/host"
	"agenttricks/internal/ratings"
)

func TestBundledHarnessSelectorsResolve(t *testing.T) {
	models, err := ratings.ResolutionModels("")
	if err != nil {
		t.Fatal(err)
	}
	for _, adapter := range host.List() {
		for _, role := range []struct {
			heavy, budget bool
		}{{}, {heavy: true}, {budget: true}} {
			for _, effort := range catalog.EffortNames() {
				id, _ := host.DefaultModel(adapter.Name, role.heavy, effort, role.budget)
				if id == "" {
					continue
				}
				opts := catalog.Options{Provider: host.DefaultProvider(adapter.Name), Model: id, Models: models}
				if _, err := catalog.Resolve("builder", opts); err != nil {
					t.Errorf("default for %s with %q: %v", adapter.Name, id, err)
				}
			}
		}
	}
}

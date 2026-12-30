package ratings

import (
	"testing"
	"time"

	"agenttricks/internal/catalog"
)

// Every current, priced model of a family the catalog tracks must be reachable
// through family@latest: the catalog may not lag behind the price evidence.
func TestPricedCurrentModelsResolveToNewestRelease(t *testing.T) {
	prices, err := ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the same combined inventory used by plan, expand and the dashboard.
	published, err := ResolutionModels("")
	if err != nil {
		t.Fatal(err)
	}
	inventory := catalog.ModelsWith(published)
	for _, p := range prices {
		if p.Archived || p.Route != p.Provider || p.Status == "deprecated" || p.Status == "beta" {
			continue
		}
		family := catalog.FamilyOf(p.Provider, p.ID)
		if family == "" {
			continue
		}
		// A model without a usable release date still has to resolve, and to
		// its own product line; only the recency comparison needs a date.
		released, dateErr := time.Parse(time.DateOnly, p.ReleaseDate)
		got, err := catalog.Resolve("builder", catalog.Options{Provider: p.Provider, Model: family + "@latest", Preview: true, Models: published})
		if err != nil {
			t.Errorf("%s/%s: %s@latest does not resolve: %v", p.Provider, p.ID, family, err)
			continue
		}
		var latest time.Time
		for _, m := range inventory {
			if m.Route == got.Route && m.ID == got.ID {
				latest = m.Released
				if latest.IsZero() {
					if d, err := time.Parse(time.DateOnly, m.ReleaseDate); err == nil {
						latest = d
					}
				}
				if m.Family != "" && m.Family != family {
					t.Errorf("%s@latest resolved %s of family %q", family, m.ID, m.Family)
				}
			}
		}
		if dateErr == nil && !latest.IsZero() && latest.Before(released) {
			t.Errorf("%s/%s (%s) is newer than %s resolved by %s@latest", p.Provider, p.ID, p.ReleaseDate, got.ID, family)
		}
	}
}

// Role defaults must stay consistent with the evidence: every
// default family is priced, and each provider's orchestrator default does not
// score below its builder default on the same metric.
func TestRoleDefaultsAreBackedByEvidence(t *testing.T) {
	prices, err := ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	scores, err := Read("")
	if err != nil {
		t.Fatal(err)
	}
	priced := map[[2]string]bool{}
	for _, p := range prices {
		if p.Archived || p.Input == nil || p.Output == nil {
			continue
		}
		if f := catalog.FamilyOf(p.Provider, p.ID); f != "" {
			priced[[2]string{p.Provider, f}] = true
		}
	}
	best := func(provider, family string) (float64, bool) {
		var top float64
		var found bool
		for _, s := range scores {
			if s.Provider == provider && s.Family == family && s.Metric == generalIndex && (!found || s.Score > top) {
				top, found = s.Score, true
			}
		}
		return top, found
	}
	for _, m := range catalog.Models() {
		if m.Route != m.Provider || m.Provider == "cursor" {
			continue
		}
		for _, role := range catalog.Roles() {
			family := catalog.DefaultFamily(m.Provider, role)
			if family != "" && !priced[[2]string{m.Provider, family}] {
				t.Errorf("%s default %s for %s has no price evidence", m.Provider, family, role)
			}
		}
		top, okTop := best(m.Provider, catalog.DefaultFamily(m.Provider, "orchestrator"))
		low, okLow := best(m.Provider, catalog.DefaultFamily(m.Provider, "builder"))
		if okTop && okLow && top < low {
			t.Errorf("%s: orchestrator default scores %.0f, below builder default %.0f", m.Provider, top, low)
		}
	}
}

package ratings

import (
	"encoding/json"
	"slices"
	"testing"

	"agenttricks/internal/catalog"
)

func TestRefreshedCatalogAllowsNewModelsAndRetainsHistoricalPrices(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	builtIn, err := ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	const current, archived = "gpt-12.9-sol", "gpt-4.1-nano"
	var kept []Price
	var foundArchive bool
	for _, p := range builtIn {
		if p.Route == "openai" && p.ID == archived {
			foundArchive = true
			continue
		}
		kept = append(kept, p)
	}
	if !foundArchive {
		t.Fatalf("the built-in fixture lacks %s", archived)
	}
	kept = append(kept, Price{
		Provider: "openai", Route: "openai", ID: current, Name: "Sol 12.9", Family: "gpt-sol", Date: "2099-01-02", ReleaseDate: "2099-01",
		Source: "https://example.com/models",
	})
	snapshot, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	writeCache(t, "prices.json", string(snapshot))
	prices, err := ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(prices, func(p Price) bool {
		return p.Route == "openai" && p.ID == archived && p.Archived && p.Date != "2099-01-02" && p.Input != nil
	}) {
		t.Fatalf("missing historical rate for %s", archived)
	}
	models, err := PublishedModels("openai")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(models, func(m catalog.Model) bool {
		return m.ID == current && m.Source != "" && m.ReleaseDate == "2099-01" && m.Released.IsZero()
	}) ||
		slices.ContainsFunc(models, func(m catalog.Model) bool { return m.ID == archived }) {
		t.Fatalf("public inventory lacks %s or includes archived %s", current, archived)
	}
	resolved, err := ResolutionModels("")
	if err != nil {
		t.Fatal(err)
	}
	latest, err := catalog.Resolve("builder", catalog.Options{Provider: "openai", Model: "sol@latest", Models: resolved})
	if err != nil || latest.ID != current {
		t.Fatalf("sol@latest = %+v, %v", latest, err)
	}
}

func TestNewPublicFamilyCanSelectItsLatestRelease(t *testing.T) {
	prices := []Price{
		{Provider: "google", Route: "google", ID: "gemini-4-neon", Family: "gemini-neon", ReleaseDate: "2026-11-01"},
		{Provider: "google", Route: "google", ID: "gemini-5-neon", Family: "gemini-neon", ReleaseDate: "2027"},
	}
	latest, err := catalog.Resolve("builder", catalog.Options{Provider: "google", Model: "gemini-neon@latest", Models: modelsFromPrices(prices, "")})
	if err != nil || latest.ID != "gemini-5-neon" {
		t.Fatalf("gemini-neon@latest = %+v, %v", latest, err)
	}
}

func TestHistoricalPriceMatchingUsesProviderRouteAndID(t *testing.T) {
	base := []Price{{Provider: "a", Route: "a", ID: "shared"}, {Provider: "b", Route: "b", ID: "shared"}}
	current := []Price{{Provider: "a", Route: "a", ID: "new"}, {Provider: "b", Route: "b", ID: "shared"}}
	got, why := mergeRefreshedPrices(current, base)
	if why != "" || len(got) != 3 || !got[2].Archived || got[2].Route != "a" {
		t.Fatalf("catalog = %+v, %q", got, why)
	}
	if _, why := mergeRefreshedPrices(current[1:], base); why == "" {
		t.Fatal("snapshot with a missing route was accepted")
	}
}

func TestLatestFlashExcludesFlashX(t *testing.T) {
	models := modelsFromPrices([]Price{
		{Provider: "zai", Route: "zai", ID: "glm-12.3-flash", ReleaseDate: "2099-06-08", ReasoningEfforts: []string{"high"}},
		{Provider: "zai", Route: "zai", ID: "glm-12.4-flashx", ReleaseDate: "2099-06-09", ReasoningEfforts: []string{"high"}},
	}, "zai")
	got, err := catalog.Resolve("builder", catalog.Options{Provider: "zai", Model: "glm-flash@latest", Effort: "high", Models: models})
	if err != nil || got.ID != "glm-12.3-flash" {
		t.Fatalf("latest flash = %+v, %v", got, err)
	}
}

func TestPublishedReleaseInheritsParameterAndUsesAdvertisedEfforts(t *testing.T) {
	feed := []Price{
		{Provider: "openai", Route: "openai", ID: "gpt-12.1-astra", ReleaseDate: "2099-01-08", ReasoningEfforts: []string{"low", "high", "max"}},
		{Provider: "anthropic", Route: "anthropic", ID: "claude-sonnet-12-9", ReleaseDate: "2099-01-09", ReasoningEfforts: []string{"low", "high"}},
	}
	inventory := modelsFromPrices(feed, "")
	for i, tt := range []struct{ family, parameter, level, native string }{
		{"astra", "reasoning.effort", "xhigh", "max"},
		{"sonnet", "output_config.effort", "high", "high"},
	} {
		opts := catalog.Options{Provider: feed[i].Provider, Model: tt.family + "@latest", Effort: tt.level, Models: inventory}
		got, err := catalog.Resolve("builder", opts)
		if err != nil || got.ID != feed[i].ID || got.NativeEffort != tt.native || got.EffortParameter != tt.parameter {
			t.Errorf("resolution = %+v, %v", got, err)
		}
		opts.Effort = "medium"
		if _, err := catalog.Resolve("builder", opts); err == nil {
			t.Errorf("invented unsupported level for %s", tt.family)
		}
	}
}

func TestRefreshCannotDropEveryRateOnARoute(t *testing.T) {
	zero := 0.0
	original := Price{Provider: "a", Route: "a", ID: "old", Input: &zero, Output: &zero}
	incomplete := Price{Provider: "a", Route: "a", ID: "next", Input: &zero}
	historical := original
	historical.Archived = true
	if _, why := mergeRefreshedPrices([]Price{incomplete, historical}, []Price{original}); why == "" {
		t.Fatal("an unpriced route with an archived rate was accepted")
	}
	incomplete.Output = &zero
	if _, why := mergeRefreshedPrices([]Price{incomplete}, []Price{original}); why != "" {
		t.Fatalf("published zero is still a valid rate: %s", why)
	}
}

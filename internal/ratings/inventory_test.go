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
	const current, archived = "gpt-6.3-sol", "gpt-4.1-nano"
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
		Provider: "openai", Route: "openai", ID: current, Name: "Sol 6.3", Family: "gpt-sol", Date: "2099-01-02", ReleaseDate: "2099-01",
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
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	models, err := ResolutionModels("zai")
	if err != nil {
		t.Fatal(err)
	}
	got, err := catalog.Resolve("builder", catalog.Options{Provider: "zai", Model: "glm-flash@latest", Effort: "high", Models: models})
	if err != nil || got.ID != "glm-5.3-flash" {
		t.Fatalf("latest flash = %+v, %v", got, err)
	}
}

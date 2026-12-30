package refresh

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agenttricks/internal/ratings"
)

func TestRefreshRetainsRetiredIDsOnTheirOwnRoute(t *testing.T) {
	dir := t.TempDir()
	models, router, path := filepath.Join(dir, "models.json"), filepath.Join(dir, "router.json"), filepath.Join(dir, "prices.json")
	if err := os.WriteFile(router, []byte(priceRouterFixture), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--models-file", models, "--router-file", router, "--output", path, "--as-of"}
	for i, step := range []struct {
		date      string
		published bool
		wantDate  string
	}{
		{"2026-01-01", true, "2026-01-01"},
		{"2026-01-02", false, "2026-01-01"},
		{"2026-01-03", false, "2026-01-01"},
		{"2026-01-04", true, "2026-01-04"},
	} {
		next := map[string]map[string]json.RawMessage{"google": {"shared": json.RawMessage(priceTextFixture)}}
		if step.published {
			next["openai"] = map[string]json.RawMessage{"shared": json.RawMessage(priceTextFixture)}
		}
		if err := os.WriteFile(models, priceModelsFixture(t, next), 0600); err != nil {
			t.Fatal(err)
		}
		if err := prices(append(args, step.date)); err != nil {
			t.Fatal(err)
		}
		data, err := ratings.ReadPrices(path)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, p := range data {
			if p.ID != "shared" {
				continue
			}
			count++
			wantDate := step.date
			if p.Route == "openai" {
				wantDate = step.wantDate
			}
			if p.Archived != (p.Route == "openai" && !step.published) || p.Date != wantDate || p.Input == nil || *p.Input != 0 {
				t.Fatalf("step %d: got %+v", i, p)
			}
		}
		if count != 2 {
			t.Fatalf("step %d: found %d shared IDs", i, count)
		}
	}
}

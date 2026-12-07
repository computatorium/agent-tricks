package refresh

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agenttricks/internal/ratings"
)

func TestOlderPriceRefreshPreservesAcceptedCache(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	dir := t.TempDir()
	models, router := filepath.Join(dir, "models.json"), filepath.Join(dir, "router.json")
	if err := os.WriteFile(models, priceModelsFixture(t, nil), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(router, []byte(priceRouterFixture), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--cache", "--models-file", models, "--router-file", router, "--as-of"}
	if err := prices(append(args, "2099-11-03")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ratings.Dir(), "prices.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"2099-11-02", "2001-01-01"} {
		if err := prices(append(args, date)); err == nil {
			t.Fatal("accepted older prices")
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("changed accepted prices", err)
		}
	}
	t.Chdir(ratings.Dir())
	outputs := []string{"prices.json", filepath.Join(dir, "linked-cache", "prices.json")}
	if _, err := os.Stat("PRICES.JSON"); err == nil {
		outputs = append(outputs, "PRICES.JSON")
	}
	for _, output := range outputs {
		if filepath.IsAbs(output) {
			if err := os.Symlink(ratings.Dir(), filepath.Dir(output)); err != nil {
				t.Logf("directory symlink unavailable: %v", err)
				continue
			}
		}
		if err := prices([]string{"--output", output, "--models-file", models, "--router-file", router, "--as-of", "2099-11-02"}); err == nil {
			t.Errorf("older cache accepted via %s", output)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("changed cache via %s: %v", output, err)
		}
	}

}

func TestPartialScoreRefreshPreservesAcceptedCache(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	path, err := seedCacheFile("scores.json", ratings.EmbeddedScores())
	if err != nil {
		t.Fatal(err)
	}
	current, err := ratings.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	current[0].Date = "2099-01-01"
	before, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	err = refreshScores(path, "2099-11-02", func() ([]byte, error) { return scoreFixtureArchive(t, "alpha,OpenAI,0.9,,,latest\n"), nil })
	if err == nil {
		t.Fatal("accepted incomplete coverage")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed accepted scores", err)
	}
}

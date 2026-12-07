package ratings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRankRequiresMatchedHarness(t *testing.T) {
	rows, err := Read("")
	if err != nil {
		t.Fatal(err)
	}
	const standard, adapter = "ARC-AGI-3 Standard", "ARC-AGI-3 Provider Adapter"
	ranks, err := RankModels(rows, []string{standard, adapter}, "", "openai", "sol", "", "mean")
	if err != nil || len(ranks) != 0 {
		t.Fatalf("ranks across different harnesses: %v, %v", ranks, err)
	}

	var fixture []Score
	for _, r := range rows {
		if r.Model == "GPT-6.2 Sol" && (r.Metric == standard || r.Metric == adapter) {
			r.Metric = "ARC-AGI-3"
			fixture = append(fixture, r)
		}
	}
	path := filepath.Join(t.TempDir(), "scores.json")
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Read(path)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("same metric in different harnesses: %v, %v", loaded, err)
	}
	ranks, err = RankModels(loaded, nil, "", "", "", "", "mean")
	if err != nil || len(ranks) != 2 || ranks[0].Harness != "Provider Adapter" || ranks[1].Harness != "Standard" {
		t.Fatalf("ranks did not identify separate harnesses: %v, %v", ranks, err)
	}
}

package ratings

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/catalog"
)

func TestLadderKeepsUnpricedModelsAndExactBenchmarkRuns(t *testing.T) {
	const epoch = "https://epoch.ai/benchmarks/use-this-data"
	prices := []Price{
		{Provider: "openai", Route: "openai", ID: "moving", Name: "GPT-6.2 Astra", CanonicalModelID: "openai/gpt-6.2-astra", ReleaseDate: "2026-11-17"},
		{Provider: "openrouter", Route: "openrouter", ID: "openai/gpt-6.2-astra", CanonicalModelID: "openai/gpt-6.2-astra", ReleaseDate: "2026-11"},
		{Provider: "openrouter", Route: "openrouter", ID: "openai/older", CanonicalModelID: "openai/gpt-6.2-astra", ReleaseDate: "2026-10-01"},
	}
	registry := []catalog.Model{
		{Provider: "openai", Route: "openai", ID: "lab-text", Name: "Text Preview 2026", Family: "lab"},
	}
	scores := []Score{
		{Provider: "openai", Model: "GPT-6.2 Astra (max)", ModelVersion: "gpt-6.2-astra_max", Source: epoch, RunID: "max", Generation: "6.2"},
		{Provider: "openai", Model: "GPT-6.2 Astra (high)", ModelVersion: "gpt-6.2-astra_high", Source: epoch, RunID: "high"},
		{Provider: "openai", Model: "GPT-6.2 Astra", ModelVersion: "gpt-6.2-astra-fallback_max", Source: epoch, RunID: "fallback"},
		{Provider: "openai", Model: "GPT-6.2 Astra", RunID: "legacy"},
		{Provider: "other", Model: "GPT-6.2 Astra", RunID: "different publisher"},
	}
	rows := buildLadder(prices, registry, scores, true)
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4", len(rows))
	}
	for i := range 2 {
		row := rows[i]
		if row.Generation != "6.2" || row.GenerationSource != "benchmark model metadata" || row.Input != nil || row.Output != nil {
			t.Errorf("unexpected resolved row for %s: %+v", row.ID, row)
		}
		var runIDs []string
		for _, score := range row.Benchmarks {
			runIDs = append(runIDs, score.RunID)
		}
		if !slices.Equal(runIDs, []string{"max", "high", "legacy"}) {
			t.Errorf("unexpected measurements on %s: %v", row.ID, runIDs)
		}
	}
	if len(rows[2].Benchmarks) != 0 {
		t.Errorf("copied measurements across conflicting release dates: %+v", rows[2])
	}
	if rows[3].Inventory != "registry" || rows[3].Generation != "" || !slices.Contains(rows[3].Missing, "tier") || !slices.Contains(rows[3].Missing, "benchmarks") {
		t.Errorf("unpriced registry model lost missingness: %+v", rows[3])
	}
}

func TestLadderCommandFiltersAndSortsCustomPrices(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sample prices.json")
	dataset := `[
	  {"provider":"lab","id":"team/early","name":"Model Early","family":"example","generation":"6.2","release_date":"2026-01-01","source":"https://example.com","as_of":"2026-11-17","input_usd_per_million":1.2},
	  {"provider":"lab","id":"team/recent","name":"Model Recent","family":"example","generation":"6.10","release_date":"2026-11-15","source":"https://example.com","as_of":"2026-11-17","output_usd_per_million":0,"tool_call":false,"output_tokens_per_second":240,"input_modalities":["text","image"]},
	  {"provider":"lab","id":"team/unknown","family":"example","source":"https://example.com","as_of":"2026-11-17"},
	  {"provider":"other","id":"other-model","family":"example","source":"https://example.com","as_of":"2026-11-17"}
	]`
	if err := os.WriteFile(file, []byte(dataset), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"--source", file, "--provider", "lab", "--family", "example", "--sort", "generation", "--json"}
	if err := ladderCommand(args, &out); err != nil {
		t.Fatal(err)
	}
	var rows []ladderEntry
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].ID != "team/recent" || rows[1].ID != "team/early" || rows[2].ID != "team/unknown" {
		t.Fatalf("unexpected generation ladder: %s", out.String())
	}
	first := rows[0]
	if first.Output == nil || *first.Output != 0 || first.ToolCall == nil || *first.ToolCall || first.OutputTokensPerSecond == nil || *first.OutputTokensPerSecond != 240 {
		t.Fatalf("lost known zero, false, or numeric value: %+v", first)
	}
	if !slices.Equal(first.InputModalities, []string{"text", "image"}) || slices.Contains(first.Missing, "tool_call") || !slices.Contains(first.Missing, "reasoning") {
		t.Fatalf("incorrect feature metadata: %+v", first)
	}
	out.Reset()
	if err := ladderCommand([]string{"--source", file, "--model", "lab/team/recent", "--generation", "6.10"}, &out); err != nil {
		t.Fatal(err)
	}
	if output := out.String(); !strings.Contains(output, "Model routes 1") || !strings.Contains(output, "?/0") || !strings.Contains(output, "240") || !strings.Contains(output, "no/?/?/?") {
		t.Fatalf("unexpected compact ladder:\n%s", output)
	}
	if err := ladderCommand([]string{"--sort", "quality"}, io.Discard); err == nil {
		t.Fatal("unknown sort succeeded")
	}
}

func TestLadderLabelsMeasuredSpeedAndPreservesUnknownRouteThroughput(t *testing.T) {
	published, speed, firstAnswer := 24., 66., 134.86
	rows := []ladderEntry{
		{Price: Price{ID: "unknown"}},
		{Price: Price{ID: "published", OutputTokensPerSecond: &published}},
		{Price: Price{Route: "openrouter", ID: "openai/test-model"}, Benchmarks: []Score{
			{Provider: "openai", Effort: "max", Speed: &speed, FirstAnswerSeconds: &firstAnswer, SpeedSource: "https://example.com/speeds"},
		}},
	}
	sortLadder(rows, "speed")
	if rows[0].ID != "openai/test-model" || rows[0].OutputTokensPerSecond != nil || rows[2].ID != "unknown" {
		t.Fatalf("unexpected sorted speed evidence: %+v", rows)
	}
	var out bytes.Buffer
	if err := writeLadder(&out, rows, "speed"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"66 (example.com benchmark, openai max)", "134.86 (example.com benchmark, openai max)", "FIRST ANSWER SEC"} {
		if !strings.Contains(out.String(), value) {
			t.Errorf("missing %q in speed table:\n%s", value, out.String())
		}
	}
}

func TestEmbeddedLadderIncludesEveryPublishedRouteModel(t *testing.T) {
	prices, err := ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	scores, err := Read("")
	if err != nil {
		t.Fatal(err)
	}
	rows := buildLadder(prices, catalog.Models(), scores, true)
	var published, unpriced, scored int
	for _, row := range rows {
		if row.Inventory == "published" {
			published++
		}
		if row.Inventory == "published" && row.Input == nil && row.Output == nil {
			unpriced++
		}
		if len(row.Benchmarks) > 0 {
			scored++
		}
	}
	if published != len(prices) || unpriced == 0 || scored == 0 {
		t.Fatalf("ladder coverage published=%d/%d unpriced=%d scored=%d", published, len(prices), unpriced, scored)
	}
}

func TestLadderDoesNotTransferFlashRunsToFlashX(t *testing.T) {
	for _, fixture := range []struct {
		id       string
		hasScore bool
	}{
		{"glm-5.3-flash", true},
		{"glm-5.3-flashx", false},
	} {
		var out bytes.Buffer
		if err := ladderCommand([]string{"--route", "zai", "--model", "zai/" + fixture.id, "--json"}, &out); err != nil {
			t.Fatal(err)
		}
		var rows []ladderEntry
		if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || (len(rows[0].Benchmarks) > 0) != fixture.hasScore {
			t.Fatalf("%s returned %s", fixture.id, out.String())
		}
	}
}

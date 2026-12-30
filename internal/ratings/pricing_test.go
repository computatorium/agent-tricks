package ratings

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEstimateCostCountsEachInputTokenOnce(t *testing.T) {
	input, cacheRead, cacheWrite, output := 8.0, 0.4, 10.0, 40.0
	p := Price{Input: &input, CacheRead: &cacheRead, CacheWrite: &cacheWrite, Output: &output}
	usage := TokenUsage{Input: 1_000_000, CacheRead: 250_000, CacheWrite: 50_000, Output: 500_000, Requests: 3}
	estimate, err := EstimateCost(p, usage)
	if err != nil {
		t.Fatal(err)
	}
	if estimate.TotalUSD == nil || math.Abs(*estimate.TotalUSD-78.6) > 1e-10 {
		t.Fatalf("estimate = %+v; want USD 78.60", estimate)
	}
	if estimate.Components[0].TokensPerRequest != 700_000 {
		t.Fatalf("uncached tokens = %d", estimate.Components[0].TokensPerRequest)
	}
	usage.CacheWrite = 800_000
	if _, err := EstimateCost(p, usage); err == nil {
		t.Fatal("accepted overlapping cached input")
	}
}

func TestEstimateCostDistinguishesZeroAndUnknown(t *testing.T) {
	zero, output := 0.0, 1.0
	p := Price{Input: &zero, Output: &output}
	estimate, err := EstimateCost(p, TokenUsage{Input: 50, CacheRead: 10, Output: 100_000, Requests: 1})
	if err != nil {
		t.Fatal(err)
	}
	if estimate.TotalUSD != nil || estimate.KnownUSD != 0.1 || len(estimate.Unavailable) != 1 || estimate.Unavailable[0] != "cached input" {
		t.Fatalf("partial estimate = %+v", estimate)
	}
	estimate, err = EstimateCost(p, TokenUsage{Input: 50, Requests: 1})
	if err != nil || estimate.TotalUSD == nil || *estimate.TotalUSD != 0 {
		t.Fatalf("free input estimate = %+v, %v", estimate, err)
	}
}

func TestPricesCommandReadsSnapshotAndReplacement(t *testing.T) {
	var out bytes.Buffer
	prices, err := ReadPrices("")
	if err != nil || len(prices) == 0 {
		t.Fatalf("read snapshot: %v", err)
	}
	sample := prices[0]
	err = priceCommand("prices", []string{"--provider", sample.Provider, "--model", sample.ID}, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"USD per million text tokens", sample.ID, sample.Date, "https://"} {
		if !strings.Contains(out.String(), expected) {
			t.Fatalf("missing %q from %q", expected, out.String())
		}
	}
	path := filepath.Join(t.TempDir(), "custom rates.json")
	data := `[
  {"provider":"openrouter","id":"Lab/Preview:v2","route":"lab-east","input_usd_per_million":0,"output_usd_per_million":2,"source":"https://example.test/rates","as_of":"2026-11-17"}
]`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = priceCommand("cost", []string{
		"--source", path, "--route", "lab-east", "--model", "Lab/Preview:v2", "--input", "35", "--cached", "5", "--output", "100000", "--requests", "2", "--json",
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var estimate CostEstimate
	if err := json.Unmarshal(out.Bytes(), &estimate); err != nil {
		t.Fatal(err)
	}
	if estimate.Price.Route != "lab-east" || estimate.Price.Currency != "USD" || estimate.Price.Unit != priceUnit ||
		estimate.TotalUSD != nil || estimate.KnownUSD != 0.4 {
		t.Fatalf("price command = %+v", estimate)
	}
}

func TestNestedTermsCannotPublishInvalidPrices(t *testing.T) {
	for _, terms := range []string{
		`{"overrides":[{"prompt":"-1","min_prompt_tokens":100}]}`,
		`{"overrides":[{"completion":"1e310","min_prompt_tokens":100}]}`,
		`{"overrides":[{"completion":"1e302","min_prompt_tokens":100}]}`,
		`{"overrides":[{"utc_start":1560,"utc_end":2200}]}`,
		`{"overrides":[{"utc_start":100}]}`,
		`{"tiers":[{"input":-2,"tier":{"type":"context","size":100}}]}`,
		`{"tiers":[{"input":2,"tier":{"type":"context","size":-1}}]}`,
		`{"context_over_200k":{"cache_write":-1}}`,
		`{"cache_write_usd_per_million_by_ttl":{"1_hour":-0.1}}`,
		`{"input_cache_write_1h":"-1"}`,
	} {
		data := `[{"id":"unit","provider":"local","as_of":"2026-01-01","source":"https://example.org","terms":` + terms + "}]"
		if _, err := parsePrices([]byte(data)); err == nil {
			t.Errorf("accepted %s", terms)
		}
	}
}

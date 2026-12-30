package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/ratings"
)

func TestPublicRefreshRetiresSeedModelInListMatrixAndPlan(t *testing.T) {
	call := testCLI(t)
	const removed, remaining = "gpt-6.2-sol", "gpt-6.1-sol"
	prices, err := ratings.ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	prices = slices.DeleteFunc(prices, func(p ratings.Price) bool { return p.Route == "openai" && p.ID == removed })
	for i := range prices {
		prices[i].Date = "2099-01-01"
	}
	data, err := json.Marshal(prices)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(os.Getenv("AX_CACHE_DIR"), "evidence", "prices.json"), string(data))

	for _, args := range [][]string{
		{"models", "list", "--provider", "openai"},
		{"models", "matrix", "--ids", "--json"},
	} {
		out := commandOutput(t, call, args...)
		ids := strings.Fields(out)
		if args[1] == "matrix" {
			var matrix catalog.MatrixTable
			if err := json.Unmarshal([]byte(out), &matrix); err != nil {
				t.Fatal(err)
			}
			ids = slices.Concat(matrix.Rows...)
		}
		if slices.Contains(ids, removed) || !slices.Contains(ids, remaining) {
			t.Fatalf("%v should contain %s and omit %s", args, remaining, removed)
		}
	}

	var plan core.Plan
	out := commandOutput(t, call, "plan", "_", "build", "--host", "codex", "--model", "sol@latest", "--json", "--", "Review the parser")
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Root.Model.ID != remaining {
		t.Fatalf("sol@latest plan root = %s, want %s", plan.Root.Model.ID, remaining)
	}

	if _, err := call("plan", "_", "build", "--host", "codex", "--model", "openai/"+removed, "--json", "--", "Review the parser"); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("explicit retired model plan error = %v", err)
	}
}

func TestBuiltInPublicModelCanBeSelectedByBareID(t *testing.T) {
	call := testCLI(t)
	prices, err := ratings.ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	// Choose a public ID outside the curated selectors. Providers retire
	// individual models between snapshots.
	curated := catalog.Models()
	var model string
	for _, p := range prices {
		if p.Route == "openai" && p.Status == "" && !p.Archived && !strings.Contains(p.ID, "/") &&
			!slices.ContainsFunc(curated, func(m catalog.Model) bool { return m.Route == p.Route && m.ID == p.ID }) {
			model = p.ID
			break
		}
	}
	if model == "" {
		t.Fatal("no published OpenAI model beyond the curated selectors")
	}
	if out := commandOutput(t, call, "models", "list", "--provider", "openai"); !slices.Contains(strings.Fields(out), model) {
		t.Fatalf("public list does not include %s", model)
	}
	var plan core.Plan
	out := commandOutput(t, call, "plan", "_", "build", "--host", "codex", "--model", model, "--json", "--", "Review the parser")
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Root.Model.ID != model {
		t.Fatalf("bare ID plan root = %s, want %s", plan.Root.Model.ID, model)
	}
}

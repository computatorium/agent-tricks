package usage

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"agenttricks/internal/ratings"
)

func near(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
}

func ptr(v float64) *float64 { return &v }

// price builds a row in dollars per million tokens; zero cache values mean "not listed".
func price(provider, id string, input, output, read, write float64, terms string) ratings.Price {
	row := ratings.Price{Provider: provider, Route: provider, ID: id, Input: ptr(input), Output: ptr(output), Date: "2026-01-01"}
	if read != 0 {
		row.CacheRead = ptr(read)
	}
	if write != 0 {
		row.CacheWrite = ptr(write)
	}
	if terms != "" {
		row.Terms = json.RawMessage(terms)
	}
	return row
}

// perMillionRates builds expected Rates from per-million prices.
func perMillionRates(input, output, read, write, oneHour float64) Rates {
	return perToken(input, output, read, write, oneHour)
}

func ratesNear(a, b Rates) bool {
	return near(a.Input, b.Input) && near(a.Output, b.Output) && near(a.CacheRead, b.CacheRead) &&
		near(a.CacheWrite, b.CacheWrite) && near(a.CacheWrite1h, b.CacheWrite1h)
}

var testNow = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

// pricingTable is the reference table with every number scaled to dollars per million.
func pricingTable() []ratings.Price {
	return []ratings.Price{
		price("anthropic", "claude-x", 1e6, 2e6, 0.1e6, 1.25e6, ""),
		price("vendor", "vendor/claude-x", 9e6, 9e6, 0, 0, ""),
		price("openai", "gpt-x-codex", 3e6, 4e6, 0, 0, ""),
		price("other", "sample_spec", 0, 0, 0, 0, ""),
	}
}

func TestResolve(t *testing.T) {
	pricer := NewPricer(pricingTable(), testNow, time.Hour)
	tests := []struct {
		name, model string
		want        Rates
		priced      Priced
	}{
		{"exact, without prefix first, 1-hour write is twice input", "claude-x", perMillionRates(1e6, 2e6, 0.1e6, 1.25e6, 2e6), PricedExact},
		{"dated name", "claude-x-20260101", perMillionRates(1e6, 2e6, 0.1e6, 1.25e6, 2e6), PricedExact},
		{"iso dated name", "claude-x-2026-01-01", perMillionRates(1e6, 2e6, 0.1e6, 1.25e6, 2e6), PricedExact},
		{"at suffix", "claude-x@vertex", perMillionRates(1e6, 2e6, 0.1e6, 1.25e6, 2e6), PricedExact},
		{"provider prefix", "anthropic/claude-x", perMillionRates(1e6, 2e6, 0.1e6, 1.25e6, 2e6), PricedExact},
		{"listed with prefix", "vendor/claude-x", perMillionRates(9e6, 9e6, 9e6, 9e6, 9e6), PricedExact},
		{"base model, cache falls back to input", "gpt-x-codex-spark", perMillionRates(3e6, 4e6, 3e6, 3e6, 3e6), PricedApprox},
		{"unlisted", "gpt-x", Rates{}, PricedNone},
		{"zero priced", "sample_spec", Rates{}, PricedNone},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, priced := pricer.Resolve("", test.model)
			if priced != test.priced || !ratesNear(got, test.want) {
				t.Fatalf("Resolve(%q) = %+v, %s; want %+v, %s", test.model, got, priced, test.want, test.priced)
			}
		})
	}
}

func TestDatedEntryPreferred(t *testing.T) {
	pricer := NewPricer([]ratings.Price{
		price("openai", "gpt-x", 1, 1, 0, 0, ""),
		price("openai", "gpt-x-2026-01-02", 5, 5, 0, 0, ""),
		price("google", "flash-latest", 2, 2, 0, 0, ""),
	}, testNow, time.Hour)
	input := func(model string) (float64, Priced) {
		rates, priced := pricer.Resolve("", model)
		return rates.Input * perMillion, priced
	}
	for _, test := range []struct {
		model  string
		want   float64
		priced Priced
	}{
		{"gpt-x-2026-01-02", 5, PricedExact},
		{"gpt-x-2026-03-04", 1, PricedExact},
		{"flash-latest", 2, PricedExact},
	} {
		if got, priced := input(test.model); !near(got, test.want) || priced != test.priced {
			t.Errorf("%s = %v %s, want %v %s", test.model, got, priced, test.want, test.priced)
		}
	}
}

func TestUnusableRows(t *testing.T) {
	noOutput := price("x", "a", 1, 1, 0, 0, "")
	noOutput.Output = nil
	pricer := NewPricer([]ratings.Price{noOutput, price("x", "b", 1, 1, 0, 0, "")}, testNow, time.Hour)
	if _, priced := pricer.Resolve("", "a"); priced != PricedNone {
		t.Errorf("a row without an output price resolved as %s", priced)
	}
	if _, priced := pricer.Resolve("", "b"); priced != PricedExact {
		t.Errorf("b = %s", priced)
	}
}

func TestProviderPreference(t *testing.T) {
	pricer := NewPricer([]ratings.Price{
		price("openrouter", "anthropic/claude-y", 7, 7, 0, 0, ""),
		price("anthropic", "claude-y", 3, 3, 0, 0, ""),
		price("azure", "claude-y", 4, 4, 0, 0, ""),
	}, testNow, time.Hour)
	for _, test := range []struct {
		provider string
		want     float64
	}{{"", 3}, {"azure", 4}, {"anthropic", 3}, {"openrouter", 7}} {
		got, _ := pricer.Resolve(test.provider, "claude-y")
		if !near(got.Input*perMillion, test.want) {
			t.Errorf("provider %q: input %v, want %v", test.provider, got.Input*perMillion, test.want)
		}
	}
}

func TestCost(t *testing.T) {
	rows := []ratings.Price{
		price("anthropic", "claude-x", 1e6, 2e6, 0.1e6, 1.25e6, ""),
		price("google", "long", 1, 10, 0.1, 0, `{"context_over_200k":{"input":2,"output":15}}`),
		price("anthropic", "ttl", 4, 20, 0.4, 5, `{"cache_write_usd_per_million_by_ttl":{"1_hour":8}}`),
		price("anthropic", "claude-z", 10, 50, 1, 12.5, ""),
		price("openrouter", "anthropic/claude-z:batch", 5, 25, 0.5, 6.25, ""),
	}
	pricer := NewPricer(rows, testNow, time.Hour)
	tests := []struct {
		name   string
		event  Event
		cost   float64
		priced Priced
	}{
		{"list price", Event{Model: "claude-x", Input: 100, Output: 10}, 120, PricedExact},
		{"all token kinds", Event{Model: "claude-x", Input: 1, Output: 1, CacheRead: 10, CacheWrite: 4, CacheWrite1h: 2}, 1 + 2 + 1 + 5 + 4, PricedExact},
		{"list price beats the recorded cost", Event{Model: "claude-x", Input: 1, HasCost: true, Cost: 99}, 1, PricedExact},
		{"recorded cost", Event{Model: "mystery", Output: 5, HasCost: true, Cost: 0.25}, 0.25, PricedRecorded},
		{"no price", Event{Model: "mystery", Output: 5}, 0, PricedNone},
		{"long context below the threshold", Event{Model: "long", Input: 100_000, CacheRead: 100_000, Output: 1_000_000}, (100_000*1 + 100_000*0.1 + 10e6) / 1e6, PricedExact},
		{"long context above the threshold", Event{Model: "long", Input: 150_000, CacheRead: 100_000, Output: 1_000_000}, (150_000*2 + 100_000*0.1 + 15e6) / 1e6, PricedExact},
		{"table 1-hour write rate", Event{Model: "ttl", CacheWrite: 1_000_000, CacheWrite1h: 1_000_000}, 5 + 8, PricedExact},
		{"batch route", Event{Provider: "anthropic", Model: "claude-z", ServiceTier: "batch", Input: 1_000_000}, 5, PricedExact},
		{"standard tier", Event{Provider: "anthropic", Model: "claude-z", Input: 1_000_000}, 10, PricedExact},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cost, priced := pricer.Cost(test.event)
			if !near(cost, test.cost) || priced != test.priced {
				t.Fatalf("Cost = %v %s, want %v %s", cost, priced, test.cost, test.priced)
			}
		})
	}
}

func TestPriceStatus(t *testing.T) {
	rows := []ratings.Price{price("a", "m", 1, 1, 0, 0, "")}
	for _, test := range []struct {
		name  string
		after time.Duration
		stale bool
	}{{"fresh", 30 * 24 * time.Hour, false}, {"old", 24 * time.Hour, true}} {
		status := NewPricer(rows, testNow, test.after).Status()
		if status.Rows != 1 || status.AsOf != "2026-01-01" || status.Stale != test.stale || status.Source == "" {
			t.Errorf("%s: %+v", test.name, status)
		}
	}
	if !NewPricer(nil, testNow, time.Hour).Status().Stale {
		t.Error("an empty table must report stale")
	}
}

func TestDefaultPricerPricesCurrentModels(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	pricer, err := DefaultPricer(testNow, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input int64
		price float64
	}{{271999, 2}, {272000, 4}, {300000, 4}} {
		cost, priced := pricer.Cost(Event{Model: "openai/gpt-6.2-sol", Provider: "openrouter", Input: tc.input})
		if priced != PricedExact || !near(cost, float64(tc.input)*tc.price/perMillion) {
			t.Errorf("OpenRouter input %d costs %v (%v)", tc.input, cost, priced)
		}
	}
	for _, tc := range []struct {
		in   int64
		rate float64
	}{{99999, 0.05}, {100000, .25}, {200000, .25}} {
		got, _ := pricer.Cost(Event{Provider: "anthropic", Model: "claude-haiku-5-5", ServiceTier: "batch", Input: tc.in})
		if !near(got, float64(tc.in)*tc.rate/perMillion) {
			t.Errorf("batch input %d: %v", tc.in, got)
		}
	}
	if status := pricer.Status(); status.Rows < 100 {
		t.Fatalf("status %+v", status)
	}
	for _, model := range []string{"claude-opus-4-8", "claude-sonnet-4-5-20250929", "gpt-5.5", "gemini-2.5-pro"} {
		if _, priced := pricer.Resolve("", model); priced != PricedExact {
			t.Errorf("%s resolved as %s", model, priced)
		}
	}
}

// The long-context surcharge starts at the size the row's own context tier
// names, not at a fixed 200k.
func TestLongContextThresholdComesFromTheRow(t *testing.T) {
	terms := `{"context_over_200k":{"input":10e6,"output":20e6},"tiers":[{"input":10e6,"output":20e6,"tier":{"type":"context","size":272000}}]}`
	plain := `{"context_over_200k":{"input":10e6,"output":20e6}}`
	pricer := NewPricer([]ratings.Price{
		price("openai", "gpt-big", 1e6, 2e6, 0, 0, terms),
		price("anthropic", "claude-big", 1e6, 2e6, 0, 0, plain),
	}, testNow, time.Hour)
	tests := []struct {
		model   string
		context int64
		want    float64
	}{
		{"gpt-big", 250_000, 250_000 * 1},
		{"gpt-big", 272_001, 272_001 * 10},
		{"claude-big", 200_001, 200_001 * 10},
		{"claude-big", 200_000, 200_000 * 1},
	}
	for _, test := range tests {
		got, _ := pricer.Cost(Event{Model: test.model, Input: test.context})
		if !near(got, test.want) {
			t.Errorf("%s at %d tokens: %v, want %v", test.model, test.context, got, test.want)
		}
	}
}

func TestServiceTierFactor(t *testing.T) {
	SetTierFactors(func(provider, tier string) (float64, bool) {
		return 2, provider == "openai" && tier == "priority"
	})
	t.Cleanup(func() { SetTierFactors(func(string, string) (float64, bool) { return 0, false }) })
	pricer := NewPricer(pricingTable(), testNow, time.Hour)
	base, _ := pricer.Cost(Event{Provider: "openai", Model: "gpt-x-codex", Input: 10})
	fast, _ := pricer.Cost(Event{Provider: "openai", Model: "gpt-x-codex", Input: 10, ServiceTier: "priority"})
	other, _ := pricer.Cost(Event{Provider: "openai", Model: "gpt-x-codex", Input: 10, ServiceTier: "mystery"})
	if !near(fast, 2*base) || !near(other, base) {
		t.Fatalf("priority %v, unknown tier %v, standard %v", fast, other, base)
	}
}

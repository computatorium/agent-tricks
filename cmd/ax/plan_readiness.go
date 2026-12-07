package main

import (
	"agenttricks/internal/core"
	"agenttricks/internal/ratings"
	"agenttricks/internal/settings"
)

// readiness gathers the warnings and estimates for a plan before it renders.
// The facts come from the machine; the judgement lives in internal/core.
func (a app) readiness(p core.Plan, cfg settings.Config) ([]core.Warning, *core.Estimates) {
	est := core.EstimatePlan(p, planPrices(), a.tokenOverride())
	facts := a.planFacts(p, cfg, est.Seconds)
	return core.Preflight(p, facts, est), &est
}

// planPrices answers from the published price table; a table that cannot be
// read leaves every price unknown, which the estimate reports.
func planPrices() core.PriceFn {
	prices, err := ratings.ReadPrices("")
	if err != nil {
		return func(string, string) (core.Rate, bool) { return core.Rate{}, false }
	}
	type key struct{ route, id string }
	byModel := make(map[key]core.Rate, len(prices))
	for _, price := range prices {
		if price.Input != nil && price.Output != nil {
			byModel[key{price.Route, price.ID}] = core.Rate{InputPerM: *price.Input, OutputPerM: *price.Output}
		}
	}
	return func(route, id string) (core.Rate, bool) {
		rate, ok := byModel[key{route, id}]
		return rate, ok
	}
}

// tokenOverride is --input-tokens and --output-tokens per session, when both
// are given; preparePlan has already refused one without the other.
func (a app) tokenOverride() *core.Tokens {
	if !a.o.has("input-tokens") || !a.o.has("output-tokens") {
		return nil
	}
	in, inErr := a.o.integer("input-tokens", 0)
	out, outErr := a.o.integer("output-tokens", 0)
	if inErr != nil || outErr != nil {
		return nil // the caller reports the malformed number
	}
	return &core.Tokens{Input: in, Output: out}
}

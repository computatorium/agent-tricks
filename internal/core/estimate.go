package core

import (
	_ "embed"
	"fmt"
	"sync"

	"agenttricks/internal/bundle"
	"agenttricks/internal/catalog"
)

// Rate is a price in USD per million tokens.
type Rate struct{ InputPerM, OutputPerM float64 }

// PriceFn looks up the price of a model on a route; ok is false when none is published.
type PriceFn func(route, modelID string) (rate Rate, ok bool)

// Tokens is a count of input and output tokens.
type Tokens struct {
	Input  int `json:"input"`
	Output int `json:"output"`
}

//go:embed estimates.json
var estimateData []byte

type assumptions struct {
	Sessions map[string]Tokens `json:"session_tokens"`
	Fallback Tokens            `json:"fallback_tokens"`
	Speed    Tokens            `json:"tokens_per_second"`
	Percent  map[string]int    `json:"output_percent"`
}

var defaults = sync.OnceValues(func() (assumptions, error) {
	var a assumptions
	if err := bundle.Decode("planning estimates", estimateData, &a); err != nil {
		return a, err
	}
	return a, a.validate()
})

func (a assumptions) validate() error {
	valid := func(t Tokens) bool { return t.Input > 0 && t.Output > 0 }
	if !valid(a.Speed) || !valid(a.Fallback) || len(a.Sessions) != len(catalog.Roles()) {
		return fmt.Errorf("invalid planning speed or session defaults")
	}
	for _, role := range catalog.Roles() {
		if !valid(a.Sessions[role]) {
			return fmt.Errorf("invalid session estimate for %s", role)
		}
	}
	for _, effort := range catalog.EffortNames() {
		if a.Percent[effort] <= 0 {
			return fmt.Errorf("invalid output estimate for %s effort", effort)
		}
	}
	return nil
}

const perMillion = 1_000_000

// EstimatePlan predicts tokens, cost and time per assignment and in total. A
// wave takes as long as its slowest assignment and waves follow each other, so
// the parallel limit shows through the plan's waves. The root works alongside
// every wave, and the estimate adds its own time once. Conditional sessions
// (repairs and re-reviews) have separate token totals.
func EstimatePlan(p Plan, price PriceFn, override *Tokens) (Estimates, error) {
	model, err := defaults()
	if err != nil {
		return Estimates{}, err
	}
	est := Estimates{Estimated: true, Overridden: override != nil}
	waveTime := make(map[int]int)
	var total float64
	for _, a := range append([]Assignment{p.Root}, p.Nodes...) {
		item := model.assignment(a, price, override)
		est.Assignments = append(est.Assignments, item)
		if a.Conditional {
			est.ConditionalInputTokens += item.InputTokens
			est.ConditionalOutputTokens += item.OutputTokens
			continue
		}
		est.InputTokens += item.InputTokens
		est.OutputTokens += item.OutputTokens
		if item.CostUSD == nil {
			est.Unpriced++
		} else {
			total += *item.CostUSD
		}
		if a.ID == p.Root.ID {
			est.Seconds += item.Seconds
		} else {
			waveTime[a.Wave] = max(waveTime[a.Wave], item.Seconds)
		}
	}
	for _, s := range waveTime {
		est.Seconds += s
	}
	if est.Unpriced == 0 {
		est.CostUSD = &total
	}
	return est, nil
}

func (s assumptions) assignment(a Assignment, price PriceFn, override *Tokens) AssignmentEstimate {
	t := s.tokens(a, override)
	item := AssignmentEstimate{ID: a.ID, InputTokens: t.Input, OutputTokens: t.Output,
		Seconds: t.Output/s.Speed.Output + t.Input/s.Speed.Input}
	if rate, ok := price(a.Model.Route, a.Model.ID); ok {
		cost := float64(t.Input)*rate.InputPerM/perMillion + float64(t.Output)*rate.OutputPerM/perMillion
		item.CostUSD = &cost
	}
	return item
}

func (s assumptions) tokens(a Assignment, override *Tokens) Tokens {
	if override != nil {
		return *override
	}
	base, ok := s.Sessions[a.Role]
	if !ok {
		base = s.Fallback
	}
	percent, ok := s.Percent[a.Model.Effort]
	if !ok {
		percent = s.Percent[string(catalog.EffortMedium)]
	}
	return Tokens{Input: base.Input, Output: base.Output * percent / 100}
}

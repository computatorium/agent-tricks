package core

// Rate is a price in USD per million tokens.
type Rate struct{ InputPerM, OutputPerM float64 }

// PriceFn looks up the price of a model on a route; ok is false when none is published.
type PriceFn func(route, modelID string) (rate Rate, ok bool)

// Tokens is a count of input and output tokens.
type Tokens struct{ Input, Output int }

type roleTokens struct{ input, output int }

// roleDefaults are tokens per session by role at medium effort: workers read
// and write most, owners mostly read reports.
var roleDefaults = map[string]roleTokens{
	"orchestrator": {120_000, 15_000},
	"coordinator":  {100_000, 12_000},
	"builder":      {250_000, 40_000},
	"fixer":        {150_000, 25_000},
	"integrator":   {200_000, 25_000},
	"reviewer":     {150_000, 15_000},
	"researcher":   {120_000, 12_000},
}

var fallbackTokens = roleTokens{150_000, 20_000}

// effortOutputPercent scales output (which carries reasoning) by effort.
var effortOutputPercent = map[string]int{
	"minimal": 60, "low": 70, "medium": 100, "high": 150, "xhigh": 220, "max": 260,
}

// The token rates estimate time spent generating output and reading input.
const (
	outputTokensPerSecond = 50
	inputTokensPerSecond  = 4_000
	perMillion            = 1_000_000
)

// EstimatePlan predicts tokens, cost and time per assignment and in total. A
// wave takes as long as its slowest assignment and waves follow each other, so
// the parallel limit shows through the plan's waves. The root works alongside
// every wave, and the estimate adds its own time once. Conditional sessions
// (repairs and re-reviews) have separate token totals.
func EstimatePlan(p Plan, price PriceFn, override *Tokens) Estimates {
	est := Estimates{Estimated: true, Overridden: override != nil}
	waveTime := make(map[int]int)
	var total float64
	for _, a := range append([]Assignment{p.Root}, p.Nodes...) {
		item := estimateAssignment(a, price, override)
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
	return est
}

func estimateAssignment(a Assignment, price PriceFn, override *Tokens) AssignmentEstimate {
	t := assignmentTokens(a, override)
	item := AssignmentEstimate{ID: a.ID, InputTokens: t.Input, OutputTokens: t.Output,
		Seconds: t.Output/outputTokensPerSecond + t.Input/inputTokensPerSecond}
	if rate, ok := price(a.Model.Route, a.Model.ID); ok {
		cost := float64(t.Input)*rate.InputPerM/perMillion + float64(t.Output)*rate.OutputPerM/perMillion
		item.CostUSD = &cost
	}
	return item
}

func assignmentTokens(a Assignment, override *Tokens) Tokens {
	if override != nil {
		return *override
	}
	base, ok := roleDefaults[a.Role]
	if !ok {
		base = fallbackTokens
	}
	percent, ok := effortOutputPercent[a.Model.Effort]
	if !ok {
		percent = 100
	}
	return Tokens{Input: base.input, Output: base.output * percent / 100}
}

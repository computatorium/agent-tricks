package planning

import (
	"context"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/ratings"
	"agenttricks/internal/usage"
	"agenttricks/internal/workflow"
)

// Assess reads no credentials. The caller supplies local subscription windows
// so a dashboard preview can reuse the current readings without another scan.
func Assess(ctx context.Context, dir, harness string, p *core.Plan, tokens *core.Tokens, plans []usage.Plan, now time.Time) error {
	est, err := core.EstimatePlan(*p, planPrices(), tokens)
	if err != nil {
		return err
	}
	f := core.Facts{Host: harness, Now: now, Git: workflow.IsRepository(ctx, dir)}
	if info, err := host.Lookup(harness); err == nil {
		f.HostKnown, f.HostSelectsModel, f.HostSelectsEffort = true, info.Model, info.Effort
	}
	if provider := planProvider(*p); provider != "" {
		f.Limit = tightestWindow(plans, provider, now, time.Duration(est.Seconds)*time.Second)
	}
	p.Estimates = &est
	p.Warnings = append(p.Warnings, core.Preflight(*p, f, est)...)
	return nil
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

// A plan exported from a chat often leaves its root model unspecified. Its
// delegated work can still identify a provider. A mixed-provider estimate
// cannot be compared with a single subscription window.
func planProvider(p core.Plan) string {
	provider := p.Root.Model.Provider
	for _, node := range p.Nodes {
		if node.Conditional || node.Model.Provider == "" {
			continue
		}
		if provider == "" {
			provider = node.Model.Provider
		} else if provider != node.Model.Provider {
			return ""
		}
	}
	return provider
}

// tightestWindow picks the window with the least left among the plans of one
// provider. A supported projection within the run takes priority if we can
// attribute it to the account and an account-wide window.
func tightestWindow(plans []usage.Plan, provider string, now time.Time, duration time.Duration) *core.LimitWindow {
	var best, imminent *core.LimitWindow
	accounts := 0
	for _, plan := range plans {
		if plan.Provider != provider {
			continue
		}
		accounts++
		if accounts > 1 {
			return nil // the plan does not identify which login the harness will use
		}
		for _, w := range plan.Windows {
			if w.GiftedReset != nil || (!w.Resets.IsZero() && !w.Resets.After(now)) {
				continue
			}
			candidate := core.LimitWindow{Label: w.Label, Used: w.Used, Resets: w.Resets}
			if w.Label == usage.LabelWeekly {
				candidate.CapacityUSD = plan.WeeklyValue
			}
			if best == nil || w.Used > best.Used {
				highest := candidate
				best = &highest
			}
			if projected := imminentExhaustion(w, now, duration); !projected.IsZero() && (imminent == nil || projected.Before(imminent.ExhaustsAt)) {
				candidate.ExhaustsAt = projected
				imminent = &candidate
			}
		}
	}
	if imminent != nil {
		return imminent
	}
	return best
}

func imminentExhaustion(w usage.Window, now time.Time, duration time.Duration) time.Time {
	if w.Label != usage.LabelFiveHour && w.Label != usage.LabelWeekly {
		return time.Time{}
	}
	f := w.Exhaustion
	if f == nil || f.ExhaustsAt == nil || (f.Confidence != usage.ForecastHigh && f.Confidence != usage.ForecastMedium) {
		return time.Time{}
	}
	at := *f.ExhaustsAt
	if at.Before(now) || !at.Before(w.Resets) || at.After(now.Add(duration)) {
		return time.Time{}
	}
	return at
}

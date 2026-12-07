package main

import (
	"context"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/settings"
	"agenttricks/internal/usage"
	usageapp "agenttricks/internal/usage/app"
	"agenttricks/internal/workflow"
)

// factsDeadline bounds the local reads a plan makes, so planning stays quick
// on a machine with a large log history.
const factsDeadline = 2 * time.Second

// planFacts reads what the plan's warnings depend on. Everything is local: no
// request is made and no credential is read.
func (a app) planFacts(p core.Plan, cfg settings.Config, seconds int) core.Facts {
	ctx, cancel := context.WithTimeout(context.Background(), factsDeadline)
	defer cancel()
	f := core.Facts{Host: cfg.Harness, Now: time.Now(), Git: workflow.IsRepository(ctx, a.dir)}
	if info, err := host.Lookup(cfg.Harness); err == nil {
		f.HostKnown, f.HostSelectsModel, f.HostSelectsEffort = true, info.Model, info.Effort
	}
	f.Limit = a.limitWindow(ctx, p, cfg, f.Now, time.Duration(seconds)*time.Second)
	return f
}

// limitWindow reads the local subscription windows for the plan's provider.
func (a app) limitWindow(ctx context.Context, p core.Plan, cfg settings.Config, now time.Time, duration time.Duration) *core.LimitWindow {
	provider := planProvider(p)
	if provider == "" {
		return nil
	}
	conf := usageapp.Config{Offline: true, UseCache: true}.WithSettings(cfg)
	session, err := usageapp.Open(conf)
	if err != nil {
		return nil // no usage data means no limit warning
	}
	defer session.Close() // the cache is an optimisation only
	if _, err := session.Refresh(ctx, nil); err != nil {
		return nil
	}
	return tightestWindow(session.Snapshot(usage.Filter{}).Plans, provider, now, duration)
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

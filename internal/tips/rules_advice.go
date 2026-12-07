package tips

import (
	"fmt"
	"math"
	"slices"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/host"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/logs"
	"agenttricks/internal/usage/report"
)

const (
	// budgetFloor is the weekly spend, in dollars, below which a budget is not worth suggesting.
	budgetFloor = 20.0
	// budgetHeadroom leaves room above the recent rate, and budgetStep rounds the figure up.
	budgetHeadroom = 1.25
	budgetStep     = 10.0
	// fitNeed is the most of a cheaper tier's allowance the busiest week may use.
	fitNeed          = 0.8
	fitMeasuredWeeks = 2
	// activeWithin is how recent a request makes a session active, as
	// usage.Stats.Active counts them.
	activeWithin = 5 * time.Minute
)

func budgetUnset(f Facts) (Tip, bool) {
	weekly := f.Snapshot.Forecast.DailyMean * daysPerWeek
	if len(f.Snapshot.Budgets) > 0 || weekly < budgetFloor {
		return Tip{}, false
	}
	limit := math.Ceil(weekly*budgetHeadroom/budgetStep) * budgetStep
	return Tip{
		Text: fmt.Sprintf("no budget set; you spend about %s a week", report.Money(weekly)),
		Do:   fmt.Sprintf("ax config set usage.budget.weekly %.0f", limit),
	}, true
}

func tierFit(f Facts) (Tip, bool) {
	var best usage.TierOption
	var plan usage.Plan
	saving := 0.0
	for _, p := range f.Snapshot.Plans {
		if p.MeasuredWeeks < fitMeasuredWeeks || !p.HasPrice {
			continue
		}
		for _, o := range p.Options {
			if gain := p.Price - o.Price; !o.Current && o.HasNeed && o.Need <= fitNeed && gain > saving {
				best, plan, saving = o, p, gain
			}
		}
	}
	return Tip{
		Text: fmt.Sprintf("%s %s would fit: your busiest week uses %s of it", plan.Name, best.Name, report.Percent(best.Need)),
		Do:   "ax usage plans", Screen: screenPlans,
	}, saving > 0
}

// Unhooked lists, by usage harness ID, the harnesses that logged a request
// lately and have a hook mechanism, but no ax hooks installed: the sessions
// the agents overview cannot see. It is empty until the overview is loaded.
func Unhooked(s usage.Snapshot, w activity.Overview) []string {
	if !w.Loaded {
		return nil
	}
	var out []string
	for _, session := range s.Stats.Sessions {
		name := logs.HostOf(session.Harness)
		if session.Last.IsZero() || s.Now.Sub(session.Last) > activeWithin || slices.Contains(out, session.Harness) || slices.Contains(w.Hooks, name) {
			continue
		}
		if events, _ := host.HookSupport(name); len(events) > 0 {
			out = append(out, session.Harness)
		}
	}
	slices.Sort(out)
	return out
}

func hooksOff(f Facts) (Tip, bool) {
	harnesses := Unhooked(f.Snapshot, f.Work)
	switch len(harnesses) {
	case 0:
		return Tip{}, false
	case 1:
		return Tip{Text: report.HarnessName(f.Snapshot, harnesses[0]) + " sessions are active, but no ax hook reports them",
			Do: "ax hook on " + logs.HostOf(harnesses[0])}, true
	}
	return Tip{Text: fmt.Sprintf("%d harnesses have active sessions, but no ax hooks", len(harnesses)), Do: "ax hook on"}, true
}

// harnessUnread speaks only of harnesses whose format ax reads: an opaque
// harness says so on ax usage setup, and a tip about it could never go away.
func harnessUnread(f Facts) (Tip, bool) {
	var names []string
	for _, h := range f.Snapshot.Harnesses {
		if h.Installed && !h.Opaque && h.Files > 0 && h.Requests == 0 {
			names = append(names, h.Name)
		}
	}
	text := ""
	switch len(names) {
	case 0:
		return Tip{}, false
	case 1:
		text = names[0] + " logs hold no readable usage"
	default:
		text = fmt.Sprintf("%d harnesses keep logs ax cannot read", len(names))
	}
	return Tip{Text: text, Do: "ax usage setup"}, true
}

func accountsOff(f Facts) (Tip, bool) {
	if option(f, "usage.accounts") != "off" || len(f.Snapshot.Plans) == 0 {
		return Tip{}, false
	}
	return Tip{Text: "account queries are off; plan limits come from logs only", Do: "ax config set usage.accounts on"}, true
}

func pricesStale(f Facts) (Tip, bool) {
	if f.Snapshot.Prices.Stale {
		for _, row := range f.Snapshot.Stats.Models {
			if row.Priced == usage.PricedExact || row.Priced == usage.PricedApprox {
				return Tip{Text: "the price table is old; costs may be off", Do: "ax models refresh --evidence prices"}, true
			}
		}
	}
	return Tip{}, false
}

func factsStale(f Facts) (Tip, bool) {
	return Tip{Text: "provider rules and plan facts are old; check the current pages", Do: "ax help usage"}, f.Snapshot.FactsStale && len(f.Snapshot.Plans) > 0
}

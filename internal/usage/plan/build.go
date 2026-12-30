// Package plan analyses flat-fee subscriptions: how much of each plan's
// limits is used, how that compares week by week, how many times a limit was
// reached, and whether another tier would fit the use (CLAUDE.md R13).
package plan

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

// problem says why an account's limits cannot be trusted, or "" when they can.
// It is a condition to act on, unlike the reading state, which is only a word.
func problem(r usage.Reading) string {
	var what string
	switch r.State {
	case usage.ReadingUnavailable:
		what = "limits unavailable"
	case usage.ReadingStale:
		what = "limits are a stale fallback"
	default:
		return ""
	}
	if r.Error == "" {
		return what
	}
	return what + ": " + r.Error
}

// owners says which subscription account a record belongs to. A record names
// its account, or only its provider, which identifies the account only when
// the provider has just one.
type owners struct {
	perProvider map[string]int
	perTier     map[[2]string]int
}

func newOwners(accounts []usage.Account) owners {
	o := owners{perProvider: map[string]int{}, perTier: map[[2]string]int{}}
	for _, a := range accounts {
		o.perProvider[a.Provider]++
		o.perTier[[2]string{a.Provider, strings.ToLower(a.Plan)}]++
	}
	return o
}

func (o owners) owns(a usage.Account, provider, account string) bool {
	if account != "" {
		return account == a.Key && (provider == "" || provider == a.Provider)
	}
	return provider == a.Provider && o.perProvider[a.Provider] == 1
}

// ownsSample also lets the sample's plan name pick between several accounts of one provider.
func (o owners) ownsSample(a usage.Account, s usage.LimitSample) bool {
	if s.Root != "" && s.Account == "" {
		return false
	}
	if o.owns(a, s.Provider, s.Account) {
		return true
	}
	tier := [2]string{a.Provider, strings.ToLower(a.Plan)}
	return s.Account == "" && s.Provider == a.Provider && a.Plan != "" &&
		strings.EqualFold(s.Plan, a.Plan) && o.perTier[tier] == 1
}

func catalogFor(a usage.Account, catalogs []usage.PlanCatalog) (usage.PlanCatalog, bool) {
	var found usage.PlanCatalog
	ok := false
	for _, c := range catalogs {
		if c.Provider != a.Provider {
			continue
		}
		if c.Harness == a.Harness && a.Harness != "" {
			return c, true
		}
		if !ok {
			found, ok = c, true
		}
	}
	return found, ok
}

// Build returns a plan for every subscription account, most recently seen
// first. Accounts whose provider has no published tiers, such as quota-style
// accounts with windows of unknown length, get their windows and notes but no analysis.
func Build(in usage.PlanInput) []usage.Plan {
	var subscriptions []usage.Account
	for _, a := range in.Accounts {
		if a.Kind == usage.AccountSubscription {
			subscriptions = append(subscriptions, a)
		}
	}
	index := newOwners(subscriptions)
	plans := make([]usage.Plan, 0, len(subscriptions))
	for _, a := range subscriptions {
		plans = append(plans, buildOne(in, index, a))
	}
	sort.SliceStable(plans, func(i, j int) bool { return plans[i].Seen.After(plans[j].Seen) })
	return plans
}

func newPlan(a usage.Account, catalog usage.PlanCatalog, hasCatalog bool, now time.Time) usage.Plan {
	p := usage.Plan{
		Provider: a.Provider, Account: a.Key, Name: catalog.Name, Tier: a.Plan,
		State: a.Reading.State, Seen: a.Reading.Seen, Credits: slices.Clone(a.Reading.Credits), Hits: map[string]int{},
	}
	if !hasCatalog {
		p.Name = a.Provider
	}
	if p.Tier == "" {
		p.Tier = "plan"
		if a.Reading.State == usage.ReadingUnavailable {
			p.Tier = "unavailable"
		}
	}
	for _, w := range a.Reading.Windows {
		if !w.Resets.IsZero() && !w.Resets.After(now) {
			w.Used = 0
		}
		p.Windows = append(p.Windows, w)
	}
	return p
}

func buildOne(in usage.PlanInput, index owners, a usage.Account) usage.Plan {
	catalog, hasCatalog := catalogFor(a, in.Catalogs)
	samples := accountSamples(in, index, a)
	trouble := problem(a.Reading)
	a = fromSamples(a, samples, in.Now)
	p := newPlan(a, catalog, hasCatalog, in.Now)
	projectWindows(&p, a, samples, in.GiftedResets, in.Now)
	if hasCatalog {
		analysis := analysis{
			plan: &p, catalog: catalog, raw: strings.ToLower(a.Plan), now: in.Now,
			samples: samples,
			hits:    accountHits(in, index, a),
			costs:   newCosts(in.Events, in.Pricer, func(e usage.Event) bool { return ownsEvent(index, a, catalog, e) }),
			gifts:   resetsFor(in.GiftedResets, a.Key, usage.LabelWeekly, in.Now),
		}
		analysis.run()
	}
	p.Problem = trouble
	p.Notes = append(p.Notes, a.Reading.Notes...)
	return p
}

func ownsEvent(index owners, a usage.Account, catalog usage.PlanCatalog, e usage.Event) bool {
	if e.Billing == usage.BillingMetered || e.Billing == usage.BillingFree {
		return false
	}
	if e.Account != "" {
		return index.owns(a, e.Provider, e.Account)
	}
	if e.Root != "" {
		return false
	}
	return index.owns(a, e.Provider, "") && (catalog.Harness == "" || e.Harness == catalog.Harness)
}

func accountHits(in usage.PlanInput, index owners, a usage.Account) []usage.LimitHit {
	var hits []usage.LimitHit
	for _, h := range in.Hits {
		if (h.Account != "" || h.Root == "") && index.owns(a, h.Provider, h.Account) {
			hits = append(hits, h)
		}
	}
	return hits
}

// accountSamples merges the logged samples, the kept history and the current
// reading's own windows, oldest first and without repeats.
func accountSamples(in usage.PlanInput, index owners, a usage.Account) []usage.LimitSample {
	var samples []usage.LimitSample
	for _, list := range [][]usage.LimitSample{in.Samples, in.History} {
		for _, s := range list {
			if !s.Time.IsZero() && !s.Time.After(in.Now) && index.ownsSample(a, s) {
				samples = append(samples, s)
			}
		}
	}
	for _, w := range a.Reading.Windows {
		if w.Resets.After(a.Reading.Seen) && !a.Reading.Seen.IsZero() && !a.Reading.Seen.After(in.Now) {
			samples = append(samples, usage.LimitSample{
				Time: a.Reading.Seen, Provider: a.Provider, Account: a.Key, Plan: a.Plan,
				Minutes: w.Minutes, Label: w.Label, UsedPercent: w.Used * hundredPct, Resets: w.Resets,
			})
		}
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].Time.Before(samples[j].Time) })
	type identity struct {
		at, resets int64
		minutes    int
		used       float64
		label      string
		tier       string
	}
	seen := map[identity]bool{}
	return slices.DeleteFunc(samples, func(s usage.LimitSample) bool {
		id := identity{stamp(s.Time), stamp(s.Resets), s.Minutes, s.UsedPercent,
			strings.ToLower(sampleLabel(s)), strings.ToLower(s.Plan)}
		repeat := seen[id]
		seen[id] = true
		return repeat
	})
}

// fromSamples gives an account whose reading holds no windows the reading its
// harness's logs imply: the newest sample of each window length, the tier
// from the newest sample when the account names none, and the credits the log
// recorded. A reading that has windows is never replaced. The result is a
// local reading as of the newest sample.
func fromSamples(a usage.Account, samples []usage.LimitSample, now time.Time) usage.Account {
	if len(a.Reading.Windows) > 0 || len(samples) == 0 {
		return a
	}
	type scope struct {
		minutes int
		label   string
	}
	newest := map[scope]usage.LimitSample{}
	var latest usage.LimitSample
	var credits []usage.Credit
	var creditsAt time.Time
	for _, s := range samples {
		if s.Minutes <= 0 && s.Label == "" {
			continue
		}
		key := scope{s.Minutes, strings.ToLower(sampleLabel(s))}
		if have, found := newest[key]; !found || !s.Time.Before(have.Time) {
			newest[key] = s
		}
		if !s.Time.Before(latest.Time) {
			latest = s
		}
		if len(s.Credits) > 0 && !s.Time.Before(creditsAt) {
			credits, creditsAt = s.Credits, s.Time
		}
	}
	if len(newest) == 0 {
		return a
	}
	reading := a.Reading
	reading.Windows = nil
	keys := slices.SortedFunc(maps.Keys(newest), func(a, b scope) int {
		if a.minutes != b.minutes {
			return a.minutes - b.minutes
		}
		return strings.Compare(a.label, b.label)
	})
	for _, key := range keys {
		s := newest[key]
		used := min(max(s.UsedPercent/hundredPct, 0), 1)
		if !s.Resets.IsZero() && !s.Resets.After(now) {
			used = 0
		}
		reading.Windows = append(reading.Windows, usage.Window{Label: sampleLabel(s), Minutes: s.Minutes, Used: used, Resets: s.Resets})
	}
	reading.Seen, reading.State = latest.Time, usage.ReadingLocal
	if len(reading.Credits) == 0 {
		reading.Credits = slices.Clone(credits)
	}
	if a.Plan == "" {
		a.Plan = latest.Plan
	}
	a.Reading = reading
	return a
}

func sampleLabel(s usage.LimitSample) string {
	if s.Label != "" {
		return s.Label
	}
	return windowLabel(s.Minutes)
}

// windowLabel names a window by its length; the two limits every plan has
// keep their shared labels.
func windowLabel(minutes int) string {
	switch {
	case minutes == usage.SessionMinutes:
		return usage.LabelFiveHour
	case minutes == usage.WeekMinutes:
		return usage.LabelWeekly
	case minutes >= 1440:
		return fmt.Sprintf("%d-day", minutes/1440)
	case minutes >= 60:
		return fmt.Sprintf("%d-hour", minutes/60)
	}
	return fmt.Sprintf("%d-minute", minutes)
}

package usage

import (
	"math"
	"strings"
	"time"
)

const (
	daysPerBillingMonth = 30.0
	hoursPerDay         = 24
)

// moneyFilter keeps the dimensions that say whose money it is and drops those
// that cannot be told apart for a fee or a provider's bill.
func moneyFilter(f Filter) Filter {
	return Filter{Providers: f.Providers, Accounts: f.Accounts, Harnesses: f.Harnesses, Billing: f.Billing}
}

// periodDays is the length of the filter's period in days, at least 1. All
// time counts from the oldest event.
func periodDays(f Filter, start, end, first time.Time) float64 {
	if days := f.EffectiveRange().Days(); days > 0 && f.Since.IsZero() && f.Until.IsZero() {
		return float64(days)
	}
	if start.IsZero() {
		start = first
	}
	if start.IsZero() || !end.After(start) {
		return 1
	}
	return max(math.Ceil(end.Sub(start).Hours()/hoursPerDay), 1)
}

// ComputeSpend separates money paid from the API-price value of subscription
// use for the filter's period. Events are priced with pricer; provider billing
// reports and subscription fees come from accounts and catalogs. Money paid
// and subscription value stay apart: SubscriptionValue is never part of Paid.
// labelOf maps Account.Key to its label for account filter terms and may be nil.
func ComputeSpend(events []Event, pricer Pricer, f Filter, accounts []Account, catalogs []PlanCatalog, now time.Time, labelOf func(string) string) Spend {
	var s Spend
	var first time.Time
	inPeriod := f.PeriodTest(now)
	start, end := f.Period(now)
	var covered []reportSpan
	// Bills and fees carry no model, project, session or subagent breakdown.
	includeBills := len(f.Any)+len(f.Models)+len(f.Projects)+len(f.Sessions) == 0 && !f.HasSubagent
	if includeBills {
		s.Reported, s.HasReported, covered = reportedCosts(accounts, moneyFilter(f), labelOf, start, end)
	}
	for _, e := range events {
		if !inPeriod(e.Time) || !f.MatchWith(e, labelOf) {
			continue
		}
		if first.IsZero() || e.Time.Before(first) {
			first = e.Time
		}
		cost, priced := pricer.Cost(e)
		if priced == PricedNone {
			continue
		}
		switch e.Billing {
		case BillingMetered:
			s.Metered += cost
			matched, ambiguous := reportCoverage(covered, e)
			if matched {
				s.MeteredCovered += cost
			} else if ambiguous {
				s.MeteredUnattributed += cost
			}
		case BillingSubscription:
			s.SubscriptionValue += cost
		case BillingFree:
			s.Free += cost
		default:
			s.Unknown += cost
		}
	}
	if includeBills {
		s.SubscriptionFees = subscriptionFees(accounts, catalogs, moneyFilter(f), labelOf, periodDays(f, start, end, first))
	}
	return s
}

// reportSpan is the time one provider's billing report covers for one account.
type reportSpan struct {
	provider, account string
	start, end        time.Time
}

// Charges can replace a log estimate only if its account is known. An
// unscoped estimate within a reported day might already be part of that bill.
func reportCoverage(spans []reportSpan, e Event) (covered, ambiguous bool) {
	for _, span := range spans {
		if span.provider != e.Provider || e.Time.Before(span.start) || !e.Time.Before(span.end) {
			continue
		}
		if e.Account != "" && e.Account == span.account {
			return true, false
		}
		if e.Account == "" {
			ambiguous = true
		}
	}
	return false, ambiguous
}

// reportedCosts adds what providers' billing endpoints charged for the period
// and lists the spans they cover. A report belongs to the period when its
// midpoint falls inside it. Only USD is added.
func reportedCosts(accounts []Account, f Filter, labelOf func(string) string, start, end time.Time) (float64, bool, []reportSpan) {
	total, found := 0.0, false
	var spans []reportSpan
	for _, a := range accounts {
		if !f.MatchWith(Event{Provider: a.Provider, Account: a.Key, Harness: a.Harness, Billing: BillingMetered}, labelOf) {
			continue
		}
		for _, report := range a.Reading.Costs {
			mid := report.Start.Add(report.End.Sub(report.Start) / 2)
			inside := (start.IsZero() || !mid.Before(start)) && !mid.After(end)
			if inside && (report.Currency == "" || strings.EqualFold(report.Currency, "USD")) {
				total, found = total+report.Amount, true
				spans = append(spans, reportSpan{a.Provider, a.Key, report.Start, report.End})
			}
		}
	}
	return total, found, spans
}

// subscriptionFees prorates each matching subscription's monthly price over
// the period: days / 30 of a month.
func subscriptionFees(accounts []Account, catalogs []PlanCatalog, f Filter, labelOf func(string) string, days float64) float64 {
	total := 0.0
	for _, a := range accounts {
		if a.Kind != AccountSubscription || !f.MatchWith(Event{Provider: a.Provider, Account: a.Key, Harness: a.Harness, Billing: BillingSubscription}, labelOf) {
			continue
		}
		if tier, found := findTier(a, catalogs); found {
			total += tier.Price * days / daysPerBillingMonth
		}
	}
	return total
}

// findTier is the catalog tier an account is on.
func findTier(a Account, catalogs []PlanCatalog) (Tier, bool) {
	for _, catalog := range catalogs {
		if catalog.Provider != a.Provider {
			continue
		}
		for _, tier := range catalog.Tiers {
			if tier.Key != "" && strings.EqualFold(tier.Key, a.Plan) {
				return tier, true
			}
		}
	}
	return Tier{}, false
}

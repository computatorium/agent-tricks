package report

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

const (
	// hitDays is how far back limit hits and plan value look; the plan
	// analysis uses the same span.
	hitDays       = 30
	plansMaxWidth = 120
	planIndent    = 2
)

// Plans prints the full plans report: each plan's limits, credits, weekly
// trend, limits hit, value against its price and the provider's tiers
// compared, then the harnesses with no plan seen and where the catalog comes
// from.
func Plans(p *ui.Printer, s usage.Snapshot) {
	unicode := p.Caps().Unicode
	inner := min(p.Caps().Width-4, plansMaxWidth)
	p.Line("")
	for _, plan := range s.Plans {
		writeLines(p, entryLines(p, planReportRows(plan, s, inner, unicode), 12, planIndent, 0))
		p.Line("")
		if len(plan.Options) > 0 {
			writeLines(p, tableLines(p, OptionsTable(plan, unicode), planIndent+2))
			p.Line("")
		}
	}
	if len(s.Plans) == 0 {
		writeLine(p, P(ToneStrong, "No subscription limits found."))
		writeLine(p, P(ToneDim, "Sign in to a plan in a supported harness, use it once and try again; ax usage setup lists what ax can read."))
		p.Line("")
	}
	if line := noPlanLine(s, unicode); len(line) > 0 {
		writeLines(p, entryLines(p, line, 12, planIndent, 0))
		p.Line("")
	}
	if line, stale := StaleFactsLine(s, unicode); stale {
		writeLine(p, line)
	}
}

// planReportRows are the rows of one plan in the report: everything the
// card shows except the tier advice, plus limits hit and value.
func planReportRows(plan usage.Plan, s usage.Snapshot, inner int, unicode bool) []Entry {
	rows := PlanRows(plan, PlanOptions{Now: s.Now, BarWidth: max(min(inner-60, 30), 8), Detail: DetailCredits, Unicode: unicode})
	if weeks, ok := WeeksRow(plan, unicode, true); ok {
		rows = append(rows, weeks)
	}
	window := fmt.Sprintf(" in the last %d days", hitDays)
	hits := hitText(plan, unicode)
	hitTone := ToneNormal
	if hits != "" {
		hitTone = ToneWarn
	} else {
		hits = "never"
	}
	rows = append(rows, Entry{Label: P(ToneNormal, "  limits hit"), Value: join(P(hitTone, hits), P(ToneDim, window))})
	value := join(P(ToneStrong, Money(plan.Spend)), P(ToneDim, fmt.Sprintf(" of usage at API prices in the last %d days", hitDays)))
	if plan.HasPrice && plan.Price > 0 && plan.Spend > 0 {
		value = join(value, P(ToneDim, fmt.Sprintf("%s%.1f%s the plan's price", Dot(unicode), plan.Spend/plan.Price, glyphsMultiply(unicode))))
	}
	rows = append(rows, Entry{Label: P(ToneNormal, "  value"), Value: value})
	if plan.WeeklyValue > 0 {
		rows = append(rows, Entry{Value: P(ToneDim, fmt.Sprintf("a full week of the allowance %s %s at API prices, measured over %d %s of your usage",
			Approx(unicode), Money(plan.WeeklyValue), plan.MeasuredWeeks, Plural(plan.MeasuredWeeks, "week")))})
	}
	if plan.APICredit > 0 {
		rows = append(rows, Entry{Label: P(ToneNormal, "  API credit"), Value: P(ToneDim, Price(plan.APICredit)+"/month included, claimed separately")})
	}
	return rows
}

// hitText lists the limits hit, five-hour first, then weekly, then others by name.
func hitText(plan usage.Plan, unicode bool) string {
	labels := make([]string, 0, len(plan.Hits))
	for label, n := range plan.Hits {
		if n > 0 {
			labels = append(labels, label)
		}
	}
	rank := func(label string) int {
		switch label {
		case usage.LabelFiveHour:
			return 0
		case usage.LabelWeekly:
			return 1
		}
		return 2
	}
	slices.SortFunc(labels, func(a, b string) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b)) })
	parts := make([]string, len(labels))
	for i, label := range labels {
		parts[i] = fmt.Sprintf("%s %s%d", label, glyphsMultiply(unicode), plan.Hits[label])
	}
	return strings.Join(parts, Dot(unicode))
}

// coveredHarnesses are the harnesses whose usage counts against a plan seen.
func coveredHarnesses(s usage.Snapshot) map[string]bool {
	covered := map[string]bool{}
	for _, plan := range s.Plans {
		for _, a := range s.Accounts {
			if a.Key == plan.Account && a.Harness != "" {
				covered[a.Harness] = true
			}
		}
		if info, ok := provider.Lookup(plan.Provider); ok && info.Catalog != nil {
			covered[info.Catalog.Harness] = true
		}
	}
	return covered
}

// noPlanLine lists harnesses with spend but no plan seen.
func noPlanLine(s usage.Snapshot, unicode bool) []Entry {
	covered := coveredHarnesses(s)
	costs := map[string]float64{}
	for key, row := range s.Stats.Harnesses {
		if !covered[key.Harness] && row.Cost > 0 {
			costs[key.Harness] += row.Cost
		}
	}
	if len(costs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(costs))
	for id := range costs {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int { return cmp.Or(cmp.Compare(costs[b], costs[a]), cmp.Compare(a, b)) })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = HarnessName(s, id) + " " + Money(costs[id])
	}
	return []Entry{{Label: P(ToneDim, "no plan seen"), Value: join(P(ToneNormal, strings.Join(parts, Dot(unicode))),
		P(ToneDim, " at API prices in the "+RangeName(s.Stats.Range)))}}
}

// StaleFactsLine is the one line that says the published facts need checking;
// where they come from is in ax help usage and the JSON. The report and the
// dashboard both show it.
func StaleFactsLine(s usage.Snapshot, unicode bool) (Parts, bool) {
	if !s.FactsStale {
		return nil, false
	}
	return P(ToneWarn, "tier prices and allowances are old"+Dot(unicode)+"see ax help usage"), true
}

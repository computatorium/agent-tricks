package report

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

const heroLabelWidth = 10

// HeroRows are the headline rows beside the logo: the top provider, spend and
// what was paid, tokens, requests, top model, burn, trend and provider split,
// then budgets and the month-end forecast when there are any. Without usage
// it is the "no usage in this range" message and a hint.
func HeroRows(s usage.Snapshot, unicode bool) []Entry {
	stats := s.Stats
	top := stats.TopProvider()
	if top == "" {
		return []Entry{
			{Label: P(ToneAccent, "ax"), Value: P(ToneDim, "no usage in this range")},
			{},
			{Label: P(ToneDim, "hint"), Value: join(P(ToneNormal, "try a wider range (7d, 30d or all), or run "), P(ToneStrong, "ax usage setup"))},
		}
	}
	dot, theme := Dot(unicode), glyphs(unicode)
	total := stats.Total
	basis := "tokens"
	share := float64(stats.Providers[top].Tokens()) / float64(max(total.Tokens(), 1))
	if total.Cost > 0 {
		basis, share = "spend", stats.Providers[top].Cost/total.Cost
	}
	rule := func(n int) Parts { return P(ToneFaint, strings.Repeat(theme.Glyph(tui.GlyphHorizontal), n)) }
	rows := []Entry{
		{Label: P(ToneStrong, ProviderName(top)), Value: P(ToneDim, "top provider"+dot+Percent(share)+" of "+basis)},
		{Label: rule(heroLabelWidth), Value: rule(34)},
	}
	spend := join(P(ToneStrong, Money(total.Cost)), P(ToneDim, Dot(unicode)+RangeName(stats.Range)+" at API prices"))
	if trend, kind := Change(stats, unicode); kind != TrendNone {
		spend = join(spend, P(ToneDim, dot), trend)
	}
	rows = append(rows, Entry{Label: P(ToneDim, "spend"), Value: spend})
	rows = append(rows, paidRows(s.Spend, unicode)...)
	rows = append(rows,
		Entry{Label: P(ToneDim, "tokens"), Value: join(P(ToneStrong, Tokens(total.Tokens())), P(ToneDim, fmt.Sprintf(
			"%sin %s%sout %s%scache %s", dot, Tokens(total.Input), dot, Tokens(total.Output), dot, Tokens(total.CacheRead+total.CacheWrite))))},
		Entry{Label: P(ToneDim, "requests"), Value: join(P(ToneStrong, Count(total.Requests)), P(ToneDim, fmt.Sprintf(
			" across %s %s%s%s cache hit", Count(stats.SessionCount), Plural(stats.SessionCount, "session"), dot, Percent(total.CacheHit()))))},
	)
	if name, row, ok := TopModel(stats); ok {
		rows = append(rows, Entry{Label: P(ToneDim, "top model"), Value: join(P(ToneStrong, name), P(ToneDim, Dot(unicode)+CostCell(row.Priced, row.Cost, unicode)))})
	}
	if stats.Rate > 0 {
		rows = append(rows, Entry{Label: P(ToneDim, "burn"), Value: join(P(ToneStrong, Money(stats.Burn)+"/h"), P(ToneDim, fmt.Sprintf(
			"%s%s tok/min%s%d active %s", dot, Tokens(stats.Rate), dot, stats.Active, Plural(stats.Active, "session"))))})
	}
	rows = append(rows, Entry{Label: P(ToneDim, "trend"), Value: join(Spark(stats.Series, 0, ToneAccent, unicode), P(ToneDim, " "+stats.SeriesLabel))})
	if len(stats.Providers) > 1 {
		rows = append(rows, Entry{Label: P(ToneDim, "split"), Value: splitParts(stats, unicode)})
	}
	rows = append(rows, budgetRows(s, unicode)...)
	return rows
}

// TopModel is the model with the highest spend, ties to the most tokens and
// then the name; ok is false without models.
func TopModel(stats usage.Stats) (name string, row usage.Row, ok bool) {
	for model, r := range stats.Models {
		better := !ok || r.Cost > row.Cost || r.Cost == row.Cost && (r.Tokens() > row.Tokens() ||
			r.Tokens() == row.Tokens() && model < name)
		if better {
			name, row, ok = model, r, true
		}
	}
	return name, row, ok
}

// paidRows show money paid and the API-price value of subscription use as
// two separate figures, because they are different things.
func paidRows(spend usage.Spend, unicode bool) []Entry {
	var rows []Entry
	if paid := spend.Paid(); paid > 0 {
		var parts []string
		if spend.HasReported {
			parts = append(parts, Money(spend.Reported)+" billed")
		} else if spend.Metered > 0 {
			parts = append(parts, Money(spend.Metered)+" per token")
		}
		if spend.SubscriptionFees > 0 {
			parts = append(parts, Money(spend.SubscriptionFees)+" plan fees")
		}
		detail := " money paid"
		if len(parts) > 0 {
			detail += " (" + strings.Join(parts, ", ") + ")"
		}
		rows = append(rows, Entry{Label: P(ToneDim, "paid"), Value: join(P(ToneStrong, Money(paid)), P(ToneDim, detail))})
	}
	if spend.MeteredUnattributed > 0 {
		rows = append(rows, Entry{Label: P(ToneDim, "unattributed"), Value: P(ToneDim, Money(spend.MeteredUnattributed)+" estimated usage may already be billed")})
	}
	if spend.SubscriptionValue > 0 {
		rows = append(rows, Entry{Label: P(ToneDim, "value"), Value: join(P(ToneStrong, Money(spend.SubscriptionValue)),
			P(ToneDim, " of subscription use at API prices, not paid per token"))})
	}
	return rows
}

func fraction(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}
	return part / whole
}

// splitParts is a bar divided among providers with a legend.
func splitParts(stats usage.Stats, unicode bool) Parts {
	basis := func(r usage.Row) float64 { return float64(r.Tokens()) }
	if stats.Total.Cost > 0 {
		basis = func(r usage.Row) float64 { return r.Cost }
	}
	ids := make([]string, 0, len(stats.Providers))
	whole := 0.0
	for id, row := range stats.Providers {
		ids = append(ids, id)
		whole += basis(row)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(basis(stats.Providers[b]), basis(stats.Providers[a])), cmp.Compare(a, b))
	})
	fill := glyphs(unicode).Glyph(tui.GlyphBarFill)
	var bar, legend Parts
	for i, id := range ids {
		share := fraction(basis(stats.Providers[id]), whole)
		tone := ToneNormal
		if i%2 == 1 {
			tone = ToneAccent // alternate tones so neighbouring shares stay apart without provider colours
		}
		bar = append(bar, Part{Text: strings.Repeat(fill, int(share*24+0.5)), Tone: tone})
		if share >= 0.005 {
			separator := Dot(unicode)
			if len(legend) == 0 {
				separator = " "
			}
			legend = append(legend, Part{Text: separator + ProviderName(id) + " " + Percent(share), Tone: ToneDim})
		}
	}
	return join(bar, legend)
}

// budgetRows show each budget against spend so far, and the month-end forecast.
func budgetRows(s usage.Snapshot, unicode bool) []Entry {
	var rows []Entry
	for i, b := range s.Budgets {
		label := Parts(nil)
		if i == 0 {
			label = P(ToneDim, "budget")
		}
		tone := map[usage.BudgetLevel]Tone{usage.BudgetOK: ToneNormal, usage.BudgetWarn: ToneWarn, usage.BudgetExceeded: ToneBad}[b.Level]
		text := fmt.Sprintf("%s %s of %s (%s)", b.Period, Money(b.Spent), Money(b.Limit), Percent(b.Spent/max(b.Limit, 0.000001)))
		value := P(tone, text)
		if b.Forecast > b.Limit {
			value = join(value, P(ToneWarn, Dot(unicode)+"forecast "+Money(b.Forecast)))
		}
		rows = append(rows, Entry{Label: label, Value: value})
	}
	if s.Forecast.MonthEnd > 0 {
		rows = append(rows, Entry{Label: P(ToneDim, "forecast"), Value: join(P(ToneStrong, Money(s.Forecast.MonthEnd)),
			P(ToneDim, " by the end of the month at about "+Money(s.Forecast.DailyMean)+" a day"))})
	}
	return rows
}

// ModelsTable is the models with the most spend, sorted by spend then tokens.
// At most limit lines are used: when there are more models, the last line
// sums the rest. wide adds a requests column.
func ModelsTable(stats usage.Stats, limit int, wide, unicode bool) Table {
	columns := []Column{{Title: "models"}, {Title: "in", Right: true}, {Title: "out", Right: true}, {Title: "cache", Right: true}}
	if wide {
		columns = append(columns, Column{Title: "reqs", Right: true})
	}
	columns = append(columns, Column{Title: "spend", Right: true}, Column{Title: "share"})
	table := Table{Columns: columns}
	basis := func(r usage.Row) float64 { return float64(r.Tokens()) }
	if stats.Total.Cost > 0 {
		basis = func(r usage.Row) float64 { return r.Cost }
	}
	whole := basis(stats.Total)
	names := SortedModels(stats)
	shown := names
	if len(names) > limit {
		shown = names[:max(limit-1, 0)]
	}
	for _, name := range shown {
		r := stats.Models[name]
		cells := []Parts{P(ToneNormal, name), P(ToneNormal, Tokens(r.Input)), P(ToneNormal, Tokens(r.Output)), P(ToneNormal, Tokens(r.CacheRead+r.CacheWrite))}
		if wide {
			cells = append(cells, P(ToneNormal, Count(r.Requests)))
		}
		share := fraction(basis(r), whole)
		cells = append(cells, P(ToneStrong, CostCell(r.Priced, r.Cost, unicode)),
			join(Bar(share, 14, ToneNormal, unicode), P(ToneDim, fmt.Sprintf(" %4s", Percent(share)))))
		table.Rows = append(table.Rows, cells)
	}
	if rest := names[len(shown):]; len(rest) > 0 {
		var cost float64
		var tokens int64
		for _, name := range rest {
			cost += stats.Models[name].Cost
			tokens += stats.Models[name].Tokens()
		}
		cells := []Parts{P(ToneDim, fmt.Sprintf("  + %d more", len(rest))), nil, nil, P(ToneDim, Tokens(tokens))}
		if wide {
			cells = append(cells, nil)
		}
		table.Rows = append(table.Rows, append(cells, P(ToneDim, Money(cost)), nil))
	}
	return table
}

// SortedModels lists model names by spend, then tokens, then name.
func SortedModels(stats usage.Stats) []string {
	names := make([]string, 0, len(stats.Models))
	for name := range stats.Models {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		ra, rb := stats.Models[a], stats.Models[b]
		return cmp.Or(cmp.Compare(rb.Cost, ra.Cost), cmp.Compare(rb.Tokens(), ra.Tokens()), cmp.Compare(a, b))
	})
	return names
}

// FooterNotes are the fine print under a card or dashboard: what the symbols
// mean, how much has no price, and when the price table is from.
func FooterNotes(s usage.Snapshot, unicode bool) []Parts {
	var notes []Parts
	approx, recorded := false, false
	for _, r := range s.Stats.Models {
		approx = approx || r.Priced == usage.PricedApprox
		recorded = recorded || r.Priced == usage.PricedRecorded
	}
	if approx {
		notes = append(notes, P(ToneDim, Approx(unicode)+" priced as base model"))
	}
	if recorded {
		notes = append(notes, P(ToneDim, "some spend is the cost the tool recorded"))
	}
	if s.Stats.UnpricedTokens > 0 {
		notes = append(notes, P(ToneDim, fmt.Sprintf("%s %s tokens have no public price", Dash(unicode), Tokens(s.Stats.UnpricedTokens))))
	}
	if s.Prices.AsOf != "" {
		tone, text := ToneDim, "prices as of "+s.Prices.AsOf
		if s.Prices.Stale {
			tone, text = ToneWarn, text+" (may be out of date)"
		}
		notes = append(notes, P(tone, text))
	}
	return notes
}

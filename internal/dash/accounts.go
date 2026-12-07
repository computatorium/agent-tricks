package dash

import (
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// accountsGrid has a row for every account of every provider: what it is,
// how it was read and what it reported.
//
// Once ax account manages any account, a column says which ones new launches
// use; before that it would be empty.
func accountsGrid(s usage.Snapshot, logins loginView, unicode bool) grid {
	columns := []report.Column{{Title: "account"}, {Title: "provider"}, {Title: "harness"}, {Title: "billing"},
		{Title: "reading"}, {Title: "limits"}, {Title: "usage cost", Right: true}}
	accounts := view.Accounts(s, logins)
	marks := slices.ContainsFunc(accounts, func(a view.Account) bool { return a.Managed })
	if marks {
		columns = slices.Insert(columns, 1, report.Column{Title: "used by"})
	}
	g := grid{columns: columns}
	for _, a := range accounts {
		reading, harness := stateParts(a.Reading), report.HarnessName(s, a.Harness)
		if a.RegistryOnly {
			reading = report.P(report.ToneDim, string(a.Listed.Login))
			if a.Status.DisplayName != "" {
				harness = a.Status.DisplayName
			}
		}
		billing := a.Plan
		if billing == "" {
			billing = string(a.Kind)
		}
		spent, observed := s.Stats.Accounts[a.Key]
		cost := report.P(report.ToneDim, "")
		sortKeys := make(map[int]float64)
		if observed {
			cost = report.P(report.ToneNormal, report.CostCell(spent.Priced, spent.Cost, unicode))
			sortKeys[len(columns)-1] = spent.Cost
		}
		for _, w := range a.Reading.Windows {
			sortKeys[len(columns)-2] = max(sortKeys[len(columns)-2], w.Used)
		}
		cells := []report.Parts{
			report.P(report.ToneStrong, a.Display()), report.P(report.ToneNormal, report.ProviderName(a.Provider)),
			report.P(report.ToneNormal, harness), report.P(report.ToneNormal, billing),
			reading, report.P(report.ToneNormal, windowsText(a.Reading.Windows)), cost,
		}
		if marks {
			cells = slices.Insert(cells, 1, report.P(report.ToneGood, usedBy(a.Listed, report.Dot(unicode))))
		}
		g.rows = append(g.rows, rowOf(drill{usage.DimAccount, a.Key}, cells, sortKeys))
	}
	return compactAccounts(g)
}

// compactAccounts drops columns that no visible account can populate, as
// happens when all accounts were discovered in the login registry.
func compactAccounts(g grid) grid {
	if len(g.rows) == 0 {
		return g
	}
	for i := len(g.columns) - 1; i > 0; i-- {
		if slices.ContainsFunc(g.rows, func(row dataRow) bool { return row.cells[i].Plain() != "" }) {
			continue
		}
		g.columns = slices.Delete(g.columns, i, i+1)
		for j := range g.rows {
			g.rows[j].cells = slices.Delete(g.rows[j].cells, i, i+1)
			g.rows[j].sort = slices.Delete(g.rows[j].sort, i, i+1)
		}
	}
	return g
}

func stateParts(r usage.Reading) report.Parts {
	tone := report.ToneDim
	switch r.State {
	case usage.ReadingLive:
		tone = report.ToneGood
	case usage.ReadingStale, usage.ReadingUnavailable:
		tone = report.ToneWarn
	}
	return report.P(tone, string(r.State))
}

func windowsText(windows []usage.Window) string {
	parts := make([]string, len(windows))
	for i, w := range windows {
		parts[i] = fmt.Sprintf("%s %s", w.Label, report.Percent(w.Used))
	}
	return strings.Join(parts, ", ")
}

// reportedText sums what the provider's billing endpoint reported, per currency.
func reportedText(costs []usage.CostReport) string {
	totals := map[string]float64{}
	var currencies []string
	for _, c := range costs {
		if _, seen := totals[c.Currency]; !seen {
			currencies = append(currencies, c.Currency)
		}
		totals[c.Currency] += c.Amount
	}
	parts := make([]string, len(currencies))
	for i, currency := range currencies {
		parts[i] = fmt.Sprintf("%.12g %s", totals[currency], currency)
	}
	return strings.Join(parts, ", ")
}

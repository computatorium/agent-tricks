package dash

import (
	"cmp"
	"slices"
	"strings"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// providersGrid has a row for every provider with usage or an account: its
// accounts, tokens, requests, spend and share, and the harnesses tied to that provider.
func providersGrid(s usage.Snapshot, unicode bool) grid {
	g := grid{columns: []report.Column{{Title: "provider"}, {Title: "accounts", Right: true}, {Title: "tokens", Right: true},
		{Title: "requests", Right: true}, {Title: "cost", Right: true}, {Title: "share", Right: true}, {Title: "harnesses"}}}
	accountsByProvider := trackedAccounts(s)
	whole := max(s.Stats.Total.Cost, 0)
	for _, id := range providerIDs(s, accountsByProvider) {
		row, observed := s.Stats.Providers[id]
		var tokens, requests, cost, portion string
		share := 0.0
		if observed {
			tokens, requests, cost = report.Tokens(row.Tokens()), report.Count(row.Requests), report.CostCell(row.Priced, row.Cost, unicode)
			if whole > 0 {
				share = row.Cost / whole
				portion = report.Percent(share)
			}
		}
		accounts := accountsByProvider[id]
		g.rows = append(g.rows, rowOf(drill{usage.DimProvider, id}, []report.Parts{
			report.P(report.ToneStrong, report.ProviderName(id)), report.P(report.ToneNormal, report.Count(len(accounts))),
			report.P(report.ToneNormal, tokens), report.P(report.ToneNormal, requests),
			report.P(report.ToneStrong, cost),
			report.P(report.ToneNormal, portion), report.P(report.ToneDim, strings.Join(providerHarnesses(s, id, accounts), ", ")),
		}, map[int]float64{1: float64(len(accounts)), 2: float64(row.Tokens()), 3: float64(row.Requests), 4: row.Cost, 5: share}))
	}
	return g
}

func trackedAccounts(s usage.Snapshot) map[string][]usage.Account {
	byProvider := map[string][]usage.Account{}
	for _, a := range view.Accounts(s, nil) {
		byProvider[a.Provider] = append(byProvider[a.Provider], a.Account)
	}
	return byProvider
}

// providerIDs lists the providers to show, highest spend first: those with
// usage in the filtered period, and those that only have an account, unless
// the filter names other providers.
func providerIDs(s usage.Snapshot, accountsByProvider map[string][]usage.Account) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for id := range s.Stats.Providers {
		add(id)
	}
	for id := range accountsByProvider {
		add(id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		ra, rb := s.Stats.Providers[a], s.Stats.Providers[b]
		return cmp.Or(cmp.Compare(rb.Cost, ra.Cost), cmp.Compare(rb.Tokens(), ra.Tokens()), cmp.Compare(a, b))
	})
	return ids
}

// providerHarnesses lists the harnesses tied to this provider by an account
// or a session. An installed multi-provider harness supplies no such link.
func providerHarnesses(s usage.Snapshot, id string, accounts []usage.Account) []string {
	var names []string
	add := func(harness string) {
		name := report.HarnessName(s, harness)
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, a := range accounts {
		add(a.Harness)
	}
	for _, session := range s.Stats.Sessions {
		if session.Provider == id {
			add(session.Harness)
		}
	}
	slices.Sort(names)
	return names
}

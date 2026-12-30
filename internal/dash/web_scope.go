package dash

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strings"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// The two selectors are exact keys, independent of the free-text filter. Their
// choices stay available when a different account is selected in another tab.
type webScope struct {
	Search    string      `json:"search"`
	Providers []webChoice `json:"providers"`
	Accounts  []webChoice `json:"accounts"`
}

type webChoice struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Provider string `json:"provider,omitempty"`
}

func (h *webHandler) webScope(f usage.Filter, query url.Values) *webScope {
	for _, dim := range []usage.Dimension{usage.DimProvider, usage.DimAccount} {
		if query.Get(string(dim)) != "" {
			f.Clear(dim)
		}
	}
	s := h.snapshot(f)
	f.Range = ""
	out := &webScope{Search: f.String()}
	providers := make(map[string]bool)
	for id := range s.Stats.Providers {
		providers[id] = true
	}
	for _, a := range view.Accounts(s, h.m.logins) {
		providers[a.Provider] = true
		label := cmp.Or(a.Nickname, a.Label, a.Key)
		if harness := cmp.Or(a.Status.DisplayName, report.HarnessName(s, a.Harness)); harness != "" && a.Provider == "" {
			label += " · " + harness
		}
		out.Accounts = append(out.Accounts, webChoice{a.Key, report.Clean(label), a.Provider})
	}
	for id := range providers {
		if id != "" {
			out.Providers = append(out.Providers, webChoice{Value: id, Label: report.ProviderName(id)})
		}
	}
	less := func(a, b webChoice) int {
		return cmp.Or(strings.Compare(a.Provider, b.Provider), strings.Compare(a.Label, b.Label), strings.Compare(a.Value, b.Value))
	}
	slices.SortFunc(out.Providers, less)
	slices.SortFunc(out.Accounts, less)
	return out
}

func webAccounts(s usage.Snapshot, logins loginView) []webGroup {
	byProvider := make(map[string][]view.Account)
	for _, a := range view.Accounts(s, logins) {
		byProvider[a.Provider] = append(byProvider[a.Provider], a)
	}
	// Some logs identify a provider but no login. Keep the usage visible
	// without inventing a login or assigning it to a nearby subscription.
	for id := range s.Stats.Unassigned {
		if _, ok := byProvider[id]; !ok {
			byProvider[id] = nil
		}
	}
	var groups []webGroup
	for _, id := range slices.Sorted(maps.Keys(byProvider)) {
		group := webGroup{Title: cmp.Or(report.ProviderName(id), "Local logins")}
		if id != "" {
			group.webDrill = webDrill{usage.DimProvider, id}
		}
		accounts := byProvider[id]
		slices.SortFunc(accounts, func(a, b view.Account) int {
			return cmp.Or(strings.Compare(a.Display(), b.Display()), strings.Compare(a.Key, b.Key))
		})
		for _, a := range accounts {
			group.Groups = append(group.Groups, webAccount(s, a))
		}
		if spend, ok := s.Stats.Unassigned[id]; ok {
			group.usageValue(spend)
		}
		groups = append(groups, group)
	}
	return groups
}

func (g *webGroup) usageValue(spend usage.Row) {
	g.metric("Tokens", report.Tokens(spend.Tokens()), "")
	g.metric("API value", report.RowCost(spend, true), "")
}

func webAccount(s usage.Snapshot, a view.Account) webGroup {
	g := webGroup{Title: report.Clean(cmp.Or(a.Nickname, a.Label, a.Key)), webDrill: webDrill{usage.DimAccount, a.Key}}
	if a.Nickname != "" && !strings.EqualFold(a.Label, a.Nickname) {
		g.fact("Label", a.Label)
	}
	g.fact("Harness", cmp.Or(a.Status.DisplayName, report.HarnessName(s, a.Harness)))
	g.fact("Billing", cmp.Or(a.Plan, string(a.Kind)))
	g.fact("Used by", usedBy(a.Listed, " · "))
	if a.RegistryOnly {
		g.fact("Login", string(a.Listed.Login))
	} else if !s.Offline || a.Reading.State != usage.ReadingOffline {
		g.fact("Reading", string(a.Reading.State))
	}
	if spend, ok := s.Stats.Accounts[a.Key]; ok {
		g.usageValue(spend)
	}
	g.limits(s.Now, a.Reading.Windows, a.Reading.Credits)
	g.note(a.Reading.Error, "warn")
	return g
}

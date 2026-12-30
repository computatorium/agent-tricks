// Package view selects dashboard records from observed usage and local configuration.
package view

import (
	"slices"
	"strings"

	"agenttricks/internal/login"
	"agenttricks/internal/usage"
)

// Account combines a tracked billing account and its optional launcher record.
// RegistryOnly entries are configured logins without a tracked billing account.
type Account struct {
	usage.Account
	Managed      bool
	Listed       login.Listed
	Status       login.HarnessStatus
	RegistryOnly bool
}

// Accounts joins tracked accounts to credential-free launcher metadata and
// includes explicitly configured logins that have no billing record.
func Accounts(s usage.Snapshot, logins []login.HarnessStatus) []Account {
	accounts := make([]Account, 0, len(s.Accounts))
	plans := make(map[string]usage.Plan, len(s.Plans))
	for _, plan := range s.Plans {
		if plan.Account != "" {
			plans[plan.Account] = plan
		}
	}
	for _, a := range s.Accounts {
		item := described(withPlanReading(a, plans[a.Key]), logins)
		if inScope(s, item.Account) {
			accounts = append(accounts, item)
		}
	}
	for _, h := range logins {
		for _, listed := range h.Accounts {
			if !visibleLogin(listed, len(h.Accounts) > 1) {
				continue
			}
			if slices.ContainsFunc(s.Accounts, func(a usage.Account) bool {
				return SameLogin(a, h, listed)
			}) {
				continue
			}
			a := usage.Account{Key: "login:" + h.Harness + "/" + listed.ID, Harness: h.Harness,
				Label: listed.Label, Nickname: listed.Nickname, LoginID: listed.ID}
			if inScope(s, a) {
				accounts = append(accounts, Account{Account: a, Managed: true, Listed: listed, Status: h, RegistryOnly: true})
			}
		}
	}
	return accounts
}

// visibleLogin recognizes a default account once login metadata distinguishes
// it from the empty default row supplied for every adapter.
func visibleLogin(listed login.Listed, hasSibling bool) bool {
	if listed.ID == "" {
		return false
	}
	if !listed.Default() || (listed.Nickname != "" && listed.Nickname != login.DefaultID) {
		return true
	}
	return hasSibling && (listed.Login == login.LoginSignedIn || listed.Login == login.LoginParked)
}

// withPlanReading recovers windows observed in logs when direct reads did not
// supply them. The account retains any query error for its detail.
func withPlanReading(a usage.Account, plan usage.Plan) usage.Account {
	if len(plan.Windows) == 0 || len(a.Reading.Windows) > 0 || plan.State != usage.ReadingLocal {
		return a
	}
	a.Reading.State = plan.State
	a.Reading.Seen = plan.Seen
	a.Reading.Windows = plan.Windows
	if len(a.Reading.Credits) == 0 {
		a.Reading.Credits = plan.Credits
	}
	return a
}

func described(a usage.Account, logins []login.HarnessStatus) Account {
	for _, h := range logins {
		for _, listed := range h.Accounts {
			if SameLogin(a, h, listed) {
				a.Nickname = listed.Nickname
				return Account{Account: a, Managed: true, Listed: listed, Status: h}
			}
		}
	}
	return Account{Account: a}
}

// SameLogin never treats the current nickname as a stable identity.
func SameLogin(a usage.Account, h login.HarnessStatus, listed login.Listed) bool {
	return a.Harness == h.Harness && a.LoginID != "" && a.LoginID == listed.ID
}

func inScope(s usage.Snapshot, a usage.Account) bool {
	f := s.Filter
	if !f.Allows(usage.DimProvider, a.Provider) {
		return false
	}
	if _, observed := s.Stats.Accounts[a.Key]; observed {
		return true
	}
	// The aggregate removed rows outside the thresholds. Without a row we
	// cannot distinguish a filtered-out account from an unobserved one.
	if f.MinCost != 0 || f.MaxCost != 0 || f.MinTokens != 0 || f.MaxTokens != 0 {
		return false
	}
	if f.HasSubagent || len(f.Models)+len(f.Projects)+len(f.Sessions) > 0 {
		return false
	}
	event := usage.Event{Provider: a.Provider, Harness: a.Harness, Account: a.Key}
	switch a.Kind {
	case usage.AccountSubscription:
		event.Billing = usage.BillingSubscription
	case usage.AccountAPI:
		event.Billing = usage.BillingMetered
	}
	return f.MatchWith(event, func(string) string { return a.Display() })
}

// Harnesses returns detected harnesses and those with indexed logs, usage or
// tracked accounts. Setup can show the full catalog, including absent tools.
func Harnesses(s usage.Snapshot) []usage.HarnessStatus {
	seen := map[string]bool{}
	var statuses []usage.HarnessStatus
	add := func(h usage.HarnessStatus) {
		if h.ID != "" && !seen[h.ID] {
			seen[h.ID] = true
			statuses = append(statuses, h)
		}
	}
	for _, h := range s.Harnesses {
		if h.Installed || h.Files > 0 || h.Requests > 0 {
			add(h)
		}
	}
	for _, a := range s.Accounts {
		add(harnessStatus(s, a.Harness))
	}
	for key := range s.Stats.Harnesses {
		add(harnessStatus(s, key.Harness))
	}
	slices.SortFunc(statuses, func(a, b usage.HarnessStatus) int { return strings.Compare(a.Name, b.Name) })
	return statuses
}

func harnessStatus(s usage.Snapshot, id string) usage.HarnessStatus {
	for _, h := range s.Harnesses {
		if h.ID == id {
			return h
		}
	}
	return usage.HarnessStatus{ID: id, Name: id}
}

// Plans selects subscription records by their account. Plan limits are
// current readings, independent of the selected usage time range.
func Plans(s usage.Snapshot) []usage.Plan {
	var plans []usage.Plan
	for _, p := range s.Plans {
		a := usage.Account{Key: p.Account, Provider: p.Provider, Label: p.Name, Kind: usage.AccountSubscription}
		for _, account := range s.Accounts {
			if account.Key == p.Account {
				a = account
				break
			}
		}
		if inScope(s, a) {
			plans = append(plans, p)
		}
	}
	return plans
}

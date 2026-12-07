package usage

import (
	"testing"
	"time"
)

func spendFixture() ([]Event, []Account, []PlanCatalog) {
	now := localNow()
	at := now.Add(-time.Hour)
	events := []Event{
		{Time: at, Provider: "anthropic", Account: "a/max", Billing: BillingSubscription, Model: "claude-x", Input: 100},
		{Time: at, Provider: "openai", Account: "o/key", Billing: BillingMetered, Model: "gpt-x-codex", Input: 10},
		{Time: at, Provider: "openai", Account: "o/key", Billing: BillingFree, Model: "gpt-x-codex", Input: 1},
		{Time: at, Provider: "openai", Billing: BillingUnknown, Model: "gpt-x-codex", Input: 2},
		{Time: at, Provider: "openai", Billing: BillingMetered, Model: "mystery", Input: 9},
		{Time: now.AddDate(0, 0, -20), Provider: "openai", Billing: BillingMetered, Model: "gpt-x-codex", Input: 1000},
	}
	accounts := []Account{
		{Key: "a/max", Provider: "anthropic", Kind: AccountSubscription, Plan: "max"},
		{Key: "o/key", Provider: "openai", Kind: AccountAPI, Reading: Reading{Costs: []CostReport{
			{Start: now.Add(-6 * time.Hour), End: now.Add(-4 * time.Hour), Amount: 4.5, Currency: "USD"},
			{Start: now.AddDate(0, 0, -10), End: now.AddDate(0, 0, -9), Amount: 100, Currency: "USD"},
			{Start: now.Add(-6 * time.Hour), End: now.Add(-4 * time.Hour), Amount: 999, Currency: "CNY"},
		}}},
	}
	catalogs := []PlanCatalog{{Provider: "anthropic", Tiers: []Tier{{Key: "pro", Price: 20}, {Key: "max", Price: 100}}}}
	return events, accounts, catalogs
}

func TestComputeSpend(t *testing.T) {
	events, accounts, catalogs := spendFixture()
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	tests := []struct {
		filter                                              string
		metered, value, free, unknown, fees, reported, paid float64
		hasReported                                         bool
	}{
		// 10 input tokens of gpt-x-codex cost 30 dollars here; the table is per token.
		{"today", 30, 100, 3, 6, 100.0 / 30, 4.5, 30 + 4.5 + 100.0/30, true},
		{"30d", 30 + 3000, 100, 3, 6, 100, 104.5, 3030 + 104.5 + 100, true},
		{"today provider:anthropic", 0, 100, 0, 0, 100.0 / 30, 0, 100.0 / 30, false},
		{"today billing:metered", 30, 0, 0, 0, 0, 4.5, 34.5, true},
		{"today model:claude*", 0, 100, 0, 0, 0, 0, 0, false},
		{"7d", 30, 100, 3, 6, 100 * 7 / 30.0, 4.5, 34.5 + 100*7/30.0, true},
	}
	for _, test := range tests {
		t.Run(test.filter, func(t *testing.T) {
			f, err := ParseFilter(test.filter)
			if err != nil {
				t.Fatal(err)
			}
			got := ComputeSpend(events, pricer, f, accounts, catalogs, now, nil)
			if !near(got.Metered, test.metered) || !near(got.SubscriptionValue, test.value) || !near(got.Free, test.free) ||
				!near(got.Unknown, test.unknown) || !near(got.SubscriptionFees, test.fees) ||
				got.HasReported != test.hasReported || !near(got.Reported, test.reported) || !near(got.Paid(), test.paid) {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestSpendKeepsMoneyAndValueApart(t *testing.T) {
	events, accounts, catalogs := spendFixture()
	now := localNow()
	spend := ComputeSpend(events, NewPricer(pricingTable(), now, time.Hour), Filter{}, accounts, catalogs, now, nil)
	if spend.Paid() >= spend.SubscriptionValue+spend.Paid() || spend.SubscriptionValue == 0 {
		t.Errorf("subscription value must not be part of Paid: %+v", spend)
	}
}

// A report replaces the log-priced cost only of the provider that reported and
// only for the days it covers.
func TestReportReplacesOnlyWhatItCovers(t *testing.T) {
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	covered := now.Add(-5 * time.Hour)
	events := []Event{
		{Time: covered, Provider: "openai", Account: "o/key", Billing: BillingMetered, Model: "gpt-x-codex", Input: 10}, // 30, covered
		{Time: covered, Provider: "openai", Account: "org-b", Billing: BillingMetered, Model: "gpt-x-codex", Input: 10},
		{Time: covered, Provider: "openai", Billing: BillingMetered, Model: "gpt-x-codex", Input: 10},
		{Time: now.Add(-time.Hour), Provider: "openai", Billing: BillingMetered, Model: "gpt-x-codex", Input: 10}, // 30, after the report
		{Time: covered, Provider: "deepseek", Billing: BillingMetered, Model: "gpt-x-codex", Input: 10},           // 30, another provider
	}
	accounts := []Account{{Key: "o/key", Provider: "openai", Kind: AccountAPI, Reading: Reading{Costs: []CostReport{
		{Start: now.Add(-6 * time.Hour), End: now.Add(-4 * time.Hour), Amount: 50, Currency: "USD"}}}}}
	f, err := ParseFilter("today")
	if err != nil {
		t.Fatal(err)
	}
	got := ComputeSpend(events, pricer, f, accounts, nil, now, nil)
	if !near(got.Paid(), 50+3*30) || got.MeteredUnattributed != 30 {
		t.Fatalf("paid %v in %+v, want 140", got.Paid(), got)
	}
}

type scopedAccounts struct{ fakeAccounts }

func (a *scopedAccounts) Resolve(harness, root, provider string) (string, Billing) {
	switch root {
	case "a", "b":
		return root, BillingMetered
	}
	return "", BillingMetered
}

func TestSnapshotKeepsUnattributedEstimateSeparateFromBill(t *testing.T) {
	now := localNow()
	a := &scopedAccounts{}
	a.accounts = []Account{{Key: "a", Provider: "openai", Reading: Reading{Costs: []CostReport{{Start: now.Add(-time.Hour), End: now, Amount: 50, Currency: "USD"}}}}, {Key: "b", Provider: "openai"}}
	events := &fakeEvents{generation: 1}
	for _, root := range []string{"a", "b", "unknown"} {
		events.events = append(events.events, Event{Time: now.Add(-time.Minute), Harness: "pi", Root: root, Provider: "openai", Model: "gpt-x-codex", Input: 10})
	}
	e := NewEngine(EngineOptions{Events: events, Accounts: a, Pricer: NewPricer(pricingTable(), now, time.Hour), Now: func() time.Time { return now }})
	s := e.Snapshot(Filter{}).Spend
	if s.Paid() != 80 || s.MeteredUnattributed != 30 || s.MeteredCovered != 30 {
		t.Fatalf("spend %+v, paid %v", s, s.Paid())
	}
}

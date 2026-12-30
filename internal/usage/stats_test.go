package usage

import (
	"testing"
	"time"
)

func localNow() time.Time { return time.Date(2026, 1, 15, 12, 0, 0, 0, time.Local) }

func testEvent(at time.Time, model string, input, output int64, recorded float64, session string) Event {
	e := Event{Time: at, Harness: "pi", Surface: SurfaceCLI, Provider: "anthropic", Model: model, Input: input, Output: output, Session: session}
	if recorded != 0 {
		e.Cost, e.HasCost = recorded, true
	}
	return e
}

func referenceEvents(now time.Time) []Event {
	return []Event{
		testEvent(now.Add(-60*time.Second), "claude-x", 100, 10, 0, "s"),
		testEvent(now.AddDate(0, 0, -3), "claude-x", 1, 0, 0, "old"),
		testEvent(now.Add(-30*time.Second), "mystery", 0, 5, 0.25, "s"),
		testEvent(now.Add(-30*time.Second), "unpriced", 0, 7, 0, "s"),
	}
}

func TestAggregateRangesCostsAndLastHour(t *testing.T) {
	now := localNow()
	events := referenceEvents(now)
	pricer := NewPricer(pricingTable(), now, time.Hour)

	today := Aggregate(events, pricer, Filter{Range: RangeToday}, now)
	if today.Total.Requests != 3 || !near(today.Total.Cost, 120.25) || today.UnpricedTokens != 7 {
		t.Fatalf("today total %+v unpriced %d", today.Total, today.UnpricedTokens)
	}
	wantPriced := map[string]Priced{"claude-x": PricedExact, "mystery": PricedRecorded, "unpriced": PricedNone}
	for model, want := range wantPriced {
		if got := today.Models[model].Priced; got != want {
			t.Errorf("model %s priced %s, want %s", model, got, want)
		}
	}
	var minutes int64
	for _, tokens := range today.Minutes {
		minutes += tokens
	}
	if today.SessionCount != 1 || today.Active != 1 || minutes != 122 {
		t.Errorf("sessions %d active %d minutes %d", today.SessionCount, today.Active, minutes)
	}
	if !near(today.Burn, 4*120.25) || !near(today.Rate, 122.0/5) {
		t.Errorf("burn %v rate %v", today.Burn, today.Rate)
	}

	week := Aggregate(events, pricer, Filter{Range: Range7d}, now)
	if week.Total.Requests != 4 || week.SessionCount != 2 {
		t.Fatalf("week total %+v sessions %d", week.Total, week.SessionCount)
	}
	var sum float64
	for _, v := range week.Series {
		sum += v
	}
	if !near(sum, week.Total.Cost) {
		t.Errorf("series sums to %v, total %v", sum, week.Total.Cost)
	}
}

func TestAggregateEmpty(t *testing.T) {
	stats := Aggregate(nil, NewPricer(nil, localNow(), time.Hour), Filter{Range: RangeAll}, localNow())
	if stats.TopProvider() != "" || stats.Total.CacheHit() != 0 || len(stats.Series) != 48 || stats.SeriesLabel != "all time" {
		t.Errorf("%+v", stats)
	}
}

func TestTrendLayout(t *testing.T) {
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	for _, test := range []struct {
		filter Filter
		count  int
		label  string
	}{
		{Filter{}, 48, "per 30m"},
		{Filter{Range: Range7d}, 42, "per 4h"},
		{Filter{Range: Range30d}, 30, "per day"},
		{Filter{Range: RangeAll}, 48, "all time"},
		{Filter{Since: now.AddDate(0, 0, -2)}, 48, "selected period"},
	} {
		stats := Aggregate(nil, pricer, test.filter, now)
		if len(stats.Series) != test.count || stats.SeriesLabel != test.label {
			t.Errorf("%+v: %d buckets %q", test.filter, len(stats.Series), stats.SeriesLabel)
		}
	}
}

func TestPreviousPeriod(t *testing.T) {
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	yesterday := now.AddDate(0, 0, -1)
	events := []Event{
		testEvent(yesterday.Add(-time.Hour), "claude-x", 10, 0, 0, "a"), // before the same time yesterday: counts
		testEvent(yesterday.Add(time.Hour), "claude-x", 100, 0, 0, "a"), // later than now yesterday: does not
		testEvent(now.Add(-time.Minute), "claude-x", 15, 0, 0, "a"),
	}
	today := Aggregate(events, pricer, Filter{}, now)
	if !near(today.Previous, 10) {
		t.Fatalf("previous %v, want 10", today.Previous)
	}
	change, ok := today.Change()
	if !ok || !near(change, 0.5) {
		t.Errorf("change %v %v", change, ok)
	}
	if all := Aggregate(events, pricer, Filter{Range: RangeAll}, now); all.Previous != 0 {
		t.Errorf("all time has no previous period, got %v", all.Previous)
	}
}

func TestBreakdowns(t *testing.T) {
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	at := now.Add(-2 * time.Minute)
	events := []Event{
		{Time: at, Harness: "claude", Surface: SurfaceCLI, Provider: "anthropic", Account: "a/one", Billing: BillingSubscription, Model: "claude-x",
			Input: 1000, Output: 100, Reasoning: 40, CacheRead: 500, CacheWrite: 50, CacheWrite1h: 50, Session: "s1", Project: "/p/ax"},
		{Time: at.Add(time.Second), Harness: "claude", Surface: SurfaceCLI, Provider: "anthropic", Account: "a/one", Billing: BillingSubscription, Model: "claude-x",
			Input: 3000, Subagent: true, Session: "s1", Project: "/p/ax"},
		{Time: at, Harness: "codex", Surface: SurfaceIDE, Provider: "openai", Account: "", Billing: BillingMetered, Model: "gpt-x-codex",
			Input: 10, Output: 10, Session: "s2", Project: "/p/other"},
		{Time: at, Harness: "codex", Surface: SurfaceIDE, Provider: "openai", Billing: BillingFree, Model: "gpt-x-codex", Input: 1, Session: "s3"},
	}
	events[0].Account = "a/one"
	copyOfEvents := append([]Event(nil), events...)
	stats := Aggregate(events, pricer, Filter{}, now)
	for i := range events {
		if events[i] != copyOfEvents[i] {
			t.Fatal("Aggregate modified its input")
		}
	}
	claude := stats.Harnesses[HarnessKey{"claude", SurfaceCLI}]
	if claude.Requests != 2 || claude.Reasoning != 40 || claude.CacheWrite != 100 || claude.SubagentRequests != 1 ||
		claude.MaxContext != 3000 || claude.ContextSum != 3000+1600 || claude.MeanContext() != 2300 {
		t.Errorf("claude row %+v", claude)
	}
	// 1000*1 + 100*2 + 500*0.1 + 50*1.25 + 50*2 (1-hour write) = 1412.5, plus the subagent's 3000.
	if !near(claude.Cost, 1412.5+3000) || !near(claude.Subscription, claude.Cost) || claude.Metered != 0 || !near(claude.SubagentCost, 3000) {
		t.Errorf("claude money %+v", claude)
	}
	if !near(claude.SubagentShare(), 3000/4412.5) {
		t.Errorf("share %v", claude.SubagentShare())
	}
	codex := stats.Harnesses[HarnessKey{"codex", SurfaceIDE}]
	if !near(codex.Metered, 10*3+10*4) || codex.Subscription != 0 || !near(codex.Cost, 70+3) {
		t.Errorf("codex money %+v", codex)
	}
	if stats.Accounts["a/one"].Provider != "anthropic" || stats.Accounts[""].Requests != 2 {
		t.Errorf("accounts %+v", stats.Accounts)
	}
	if stats.Projects["/p/ax"].Requests != 2 || stats.Projects[""].Requests != 1 {
		t.Errorf("projects %+v", stats.Projects)
	}
	if len(stats.Sessions) != 3 || stats.Sessions[0].ID != "s1" || stats.Sessions[0].Model != "claude-x" ||
		stats.Sessions[0].Account != "a/one" || stats.Sessions[0].Harness != "claude" || !stats.Sessions[0].First.Equal(at) {
		t.Errorf("sessions %+v", stats.Sessions)
	}
	if stats.TopProvider() != "anthropic" {
		t.Errorf("top provider %q", stats.TopProvider())
	}
}

func TestFilterDimensionsAndThresholds(t *testing.T) {
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	events := []Event{
		testEvent(now.Add(-time.Minute), "claude-x", 100, 0, 0, "big"),
		testEvent(now.Add(-time.Minute), "gpt-x-codex", 1, 0, 0, "small"),
		testEvent(now.AddDate(0, 0, -2), "claude-x", 50, 0, 0, "old"),
	}
	events[1].Provider = "openai"
	stats := Aggregate(events, pricer, Filter{Providers: []string{"anthropic"}}, now)
	var minutes int64
	for _, tokens := range stats.Minutes {
		minutes += tokens
	}
	if stats.Total.Requests != 1 || minutes != 100 || stats.Active != 1 {
		t.Errorf("provider filter: %+v minutes %d active %d", stats.Total, minutes, stats.Active)
	}
	// A week sees the old event, but recent activity ignores the period.
	week := Aggregate(events, pricer, Filter{Range: Range7d, Providers: []string{"anthropic"}}, now)
	if week.Total.Requests != 2 || week.Burn != 4*100 {
		t.Errorf("week %+v burn %v", week.Total, week.Burn)
	}
	// Thresholds drop breakdown rows, not the total.
	big := Aggregate(events, pricer, Filter{MinCost: 50}, now)
	if len(big.Sessions) != 1 || big.Sessions[0].ID != "big" || len(big.Models) != 1 || big.Total.Requests != 2 {
		t.Errorf("thresholds: sessions %+v models %v total %+v", big.Sessions, big.Models, big.Total)
	}
	until := Aggregate(events, pricer, Filter{Range: Range7d, Until: now.AddDate(0, 0, -1)}, now)
	if until.Total.Requests != 1 || until.Total.Input != 50 {
		t.Errorf("until: %+v", until.Total)
	}
}

func TestPricedPromotion(t *testing.T) {
	now := localNow()
	pricer := NewPricer(pricingTable(), now, time.Hour)
	events := []Event{
		testEvent(now.Add(-time.Minute), "claude-x-9", 1, 0, 0, "s"),
		testEvent(now.Add(-time.Minute), "claude-x-9", 1, 0, 0.5, "s"),
	}
	stats := Aggregate(events, pricer, Filter{}, now)
	if stats.Models["claude-x-9"].Priced != PricedApprox || stats.UnpricedTokens != 0 {
		t.Errorf("%+v", stats.Models)
	}
}

func TestAggregateSharesModelNamesButSeparatesHarnessesAndPrices(t *testing.T) {
	now := localNow()
	known := testEvent(now, "shared", 50, 10, 3, "s")
	known.Account = "personal"
	unknown := testEvent(now, "shared", 70, 5, 0, "s")
	unknown.Provider, unknown.Harness = "other", "second"
	missing := known
	missing.Cost, missing.HasCost = 0, false
	for _, events := range [][]Event{{known, unknown, missing}, {unknown, missing, known}} {
		s := Aggregate(events, NewPricer(nil, now, time.Hour), Filter{}, now)
		if s.Active != 2 || s.SessionCount != 2 || len(s.Sessions) != 2 {
			t.Fatalf("sessions sharing an ID got merged: %+v", s.Sessions)
		}
		for _, r := range []Row{s.Total, s.Models["shared"], s.Projects[""]} {
			if r.Priced != PricedRecorded || r.CostPerRequest() != 3 || r.UnpricedRequests != 2 || r.Provider != "" {
				t.Errorf("mixed row: %+v", r)
			}
		}
		for _, r := range []Row{s.Accounts["personal"], s.ModelsFor("anthropic")["shared"], s.Providers["anthropic"], s.Sessions[0].Row} {
			if r.Priced != PricedRecorded || r.Requests != 2 || r.CostPerRequest() != 3 || r.UnpricedRequests != 1 {
				t.Errorf("priced share: %+v", r)
			}
		}
		for _, r := range []Row{s.Unassigned["other"], s.ModelsFor("other")["shared"], s.Providers["other"], s.Harnesses[HarnessKey{"second", SurfaceCLI}], s.Sessions[1].Row} {
			if r.Priced != PricedNone || r.UnpricedRequests != 1 || r.Tokens() != 75 {
				t.Errorf("unknown price: %+v", r)
			}
		}
	}
}

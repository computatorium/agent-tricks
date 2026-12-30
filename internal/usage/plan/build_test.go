package plan

import (
	"reflect"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func account(key, provider, plan string, state usage.ReadingState, seen time.Time) usage.Account {
	return usage.Account{Key: key, Provider: provider, Kind: usage.AccountSubscription, Harness: "claude", Plan: plan,
		Reading: usage.Reading{State: state, Seen: seen}}
}

func TestBuildOnePlanPerSubscriptionAccount(t *testing.T) {
	codex := usage.PlanCatalog{Provider: "openai", Name: "ChatGPT", Harness: "codex", Tiers: []usage.Tier{{Key: "plus", Name: "Plus", Price: 20}}}
	api := account("openai/key", "openai", "", usage.ReadingLive, now)
	api.Kind = usage.AccountAPI
	in := usage.PlanInput{
		Now: now, Pricer: dollarPricer{}, Catalogs: []usage.PlanCatalog{catalog(), codex},
		Accounts: []usage.Account{
			account("anthropic/a", "anthropic", "pro", usage.ReadingLive, now.Add(-time.Hour)),
			account("anthropic/b", "anthropic", "max", usage.ReadingLive, now),
			api,
			func() usage.Account {
				a := account("openai/plus", "openai", "plus", usage.ReadingLive, now.Add(-2*time.Hour))
				a.Harness = "codex"
				return a
			}(),
		},
		Samples: []usage.LimitSample{
			// Samples name their account, or only the provider (shared by the one OpenAI account).
			{Time: now.Add(-48 * time.Hour), Provider: "anthropic", Account: "anthropic/b", Plan: "max", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: now.Add(-45 * time.Hour)},
			{Time: now.Add(-24 * time.Hour), Provider: "openai", Plan: "plus", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: now.Add(-20 * time.Hour)},
			// A provider-only sample is told apart by its plan when the provider has two accounts.
			{Time: now.Add(-72 * time.Hour), Provider: "anthropic", Plan: "pro", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: now.Add(-70 * time.Hour)},
		},
		Events: []usage.Event{
			{Time: now.Add(-time.Hour), Provider: "anthropic", Account: "anthropic/a", Harness: "claude", Model: "m", Output: 5},
			{Time: now.Add(-time.Hour), Provider: "anthropic", Account: "anthropic/b", Harness: "claude", Model: "m", Output: 7},
			{Time: now.Add(-time.Hour), Provider: "openai", Harness: "codex", Model: "m", Output: 11},
			{Time: now.Add(-time.Hour), Provider: "openai", Harness: "pi", Model: "m", Output: 1000}, // another harness: not counted when the account is unknown
		},
	}
	plans := Build(in)
	var order []string
	byKey := map[string]usage.Plan{}
	for _, p := range plans {
		order = append(order, p.Account)
		byKey[p.Account] = p
	}
	if want := []string{"openai/plus", "anthropic/b", "anthropic/a"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("plans %v, want %v (accounts with no windows are seen when their newest sample was; API keys excluded)", order, want)
	}
	if a, b, o := byKey["anthropic/a"], byKey["anthropic/b"], byKey["openai/plus"]; a.Spend != 5 || b.Spend != 7 || o.Spend != 11 ||
		a.HitCount() != 1 || b.HitCount() != 1 || o.HitCount() != 1 || o.Name != "ChatGPT" || o.Tier != "Plus" {
		t.Errorf("a=%+v b=%+v o=%+v", a, b, o)
	}
}

func TestBuildWithoutCatalogHasNoAnalysis(t *testing.T) {
	quota := account("google/me", "google", "standard-tier", usage.ReadingLive, now)
	quota.Reading.Windows = []usage.Window{{Label: "gemini-pro · requests", Used: 0.25, Resets: now.Add(time.Hour)}}
	quota.Reading.Notes = []string{"Google Code Assist model quotas; not API billing."}
	plans := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{quota}})
	if len(plans) != 1 {
		t.Fatalf("%+v", plans)
	}
	p := plans[0]
	if p.Name != "google" || p.Tier != "standard-tier" || p.Weeks != nil || len(p.Options) != 0 || p.HasPrice || p.Windows[0].Used != 0.25 || p.Windows[0].HasPace {
		t.Errorf("%+v", p)
	}
	if want := []string{"Google Code Assist model quotas; not API billing."}; !reflect.DeepEqual(p.Notes, want) {
		t.Errorf("notes %q", p.Notes)
	}
}

func TestPlanNotesCarryNoRefreshBlurb(t *testing.T) {
	for _, test := range []struct {
		state   usage.ReadingState
		err     string
		problem string
		tier    string
	}{
		{usage.ReadingOffline, "", "", "plan"},
		{usage.ReadingStale, "http 429", "limits are a stale fallback: http 429", "plan"},
		{usage.ReadingUnavailable, "", "limits unavailable", "unavailable"},
		{usage.ReadingLive, "", "", "plan"},
		{usage.ReadingLocal, "", "", "plan"},
		{usage.ReadingLogsOnly, "", "", "plan"},
	} {
		t.Run(string(test.state), func(t *testing.T) {
			a := account("x/y", "other", "", test.state, now)
			a.Reading.Error = test.err
			p := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{a}})[0]
			if len(p.Notes) != 0 || p.Problem != test.problem || p.State != test.state || p.Tier != test.tier {
				t.Errorf("notes %q problem %q tier %q", p.Notes, p.Problem, p.Tier)
			}
		})
	}
}

func TestBuildWindowsThatHaveResetShowZeroUsed(t *testing.T) {
	a := claudeAccount(0.8)
	a.Reading.Windows = append(a.Reading.Windows, usage.Window{Label: usage.LabelFiveHour, Minutes: usage.SessionMinutes, Used: 0.9, Resets: now.Add(-time.Minute)})
	p := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{a}, Catalogs: []usage.PlanCatalog{catalog()}})[0]
	if p.Windows[0].Used != 0.8 || p.Windows[1].Used != 0 {
		t.Errorf("windows %+v", p.Windows)
	}
	if !p.Windows[0].HasPace {
		t.Errorf("the live weekly window should have a pace: %+v", p.Windows[0])
	}
}

func TestBuildMeasuredMultipleBetweenTiersWithoutPublishedAllowance(t *testing.T) {
	// OpenAI publishes no multiples; two measured weeks on each of two tiers give one.
	catalog := usage.PlanCatalog{Provider: "openai", Name: "ChatGPT", Harness: "codex", Tiers: []usage.Tier{
		{Key: "plus", Name: "Plus", Price: 20},
		{Key: "pro", Name: "Pro", Price: 200},
	}}
	a := account("openai/me", "openai", "plus", usage.ReadingLive, now)
	a.Harness = "codex"
	a.Reading.Windows = []usage.Window{{Label: usage.LabelWeekly, Minutes: usage.WeekMinutes, Used: 0.5, Resets: day(11, 21, 0)}}
	var samples []usage.LimitSample
	var events []usage.Event
	for i, plan := range []string{"pro", "pro", "plus", "plus"} {
		resets := day(11, 21, 0).Add(-time.Duration(i+1) * week)
		percent := 10.0
		samples = append(samples, usage.LimitSample{Time: resets.Add(-time.Hour), Provider: "openai", Account: "openai/me", Plan: plan, Minutes: usage.WeekMinutes, UsedPercent: percent, Resets: resets})
		cost := int64(100) // pro weeks: 1000 a week
		if plan == "plus" {
			cost = 10 // plus weeks: 100 a week
		}
		events = append(events, usage.Event{Time: resets.Add(-2 * time.Hour), Provider: "openai", Account: "openai/me", Model: "m", Output: cost})
	}
	p := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{a}, Catalogs: []usage.PlanCatalog{catalog}, Samples: samples, Events: events})[0]
	var pro usage.TierOption
	for _, o := range p.Options {
		if o.Name == "Pro" {
			pro = o
		}
	}
	if pro.Basis != "measured" || !near(pro.Multiple, 10) {
		t.Errorf("pro option %+v (plan value %v over %d weeks)", pro, p.WeeklyValue, p.MeasuredWeeks)
	}
}

func codexAccount(state usage.ReadingState) usage.Account {
	a := account("openai/me", "openai", "", state, time.Time{})
	a.Harness = "codex"
	return a
}

func codexCatalog() usage.PlanCatalog {
	return usage.PlanCatalog{Provider: "openai", Name: "ChatGPT", Harness: "codex", Notes: []string{"catalog note"}, Tiers: []usage.Tier{
		{Key: "plus", Name: "Plus", Price: 20, FiveHour: true},
		{Key: "pro", Name: "Pro 200", Price: 200},
	}}
}

func TestBuildFromLoggedSamplesWhenTheReadingHasNoWindows(t *testing.T) {
	credits := []usage.Credit{{Kind: usage.CreditUsage, Unit: "credits", Balance: 12, HasBalance: true}}
	weekReset := now.Add(84 * time.Hour)
	samples := []usage.LimitSample{
		{Time: now.Add(-3 * time.Hour), Provider: "openai", Plan: "plus", Minutes: usage.SessionMinutes, UsedPercent: 90, Resets: now.Add(-time.Hour)},
		{Time: now.Add(-2 * time.Hour), Provider: "openai", Plan: "pro", Minutes: usage.SessionMinutes, UsedPercent: 30, Resets: now.Add(2 * time.Hour)},
		{Time: now.Add(-time.Hour), Provider: "openai", Plan: "pro", Minutes: usage.WeekMinutes, UsedPercent: 130, Resets: weekReset},
		{Time: now.Add(-10 * time.Minute), Provider: "openai", Plan: "pro", Minutes: 1440, UsedPercent: 5, Resets: now.Add(time.Hour), Credits: credits},
		{Time: now.Add(-5 * time.Minute), Provider: "openai", Plan: "pro", Minutes: 90, UsedPercent: 5, Resets: now.Add(time.Hour)},
		{Time: now.Add(-4 * time.Minute), Provider: "openai", Plan: "pro", Minutes: 20, UsedPercent: 5, Resets: now.Add(-time.Minute)},
		{Time: now.Add(-4 * time.Minute), Provider: "anthropic", Plan: "max", Minutes: 60, UsedPercent: 5, Resets: now.Add(time.Hour)}, // another provider
	}
	in := usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{codexAccount(usage.ReadingOffline)},
		Catalogs: []usage.PlanCatalog{codexCatalog()}, Samples: samples}
	p := Build(in)[0]
	if p.State != usage.ReadingLocal || !p.Seen.Equal(now.Add(-4*time.Minute)) || p.Tier != "Pro 200" || p.Price != 200 || len(p.Options) != 2 {
		t.Fatalf("plan %+v", p)
	}
	type shown struct {
		label string
		used  float64
	}
	var got []shown
	for _, w := range p.Windows {
		got = append(got, shown{w.Label, w.Used})
	}
	want := []shown{{"20-minute", 0}, {"1-hour", 0.05}, {"5-hour", 0.3}, {"1-day", 0.05}, {"weekly", 1}}
	if len(got) != len(want) {
		t.Fatalf("windows %+v", got)
	}
	// 90 minutes is "1-hour" like the reference's integer division.
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("window %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	weekly := p.Windows[4]
	if !weekly.HasPace || !weekly.Resets.Equal(weekReset) || len(p.Credits) != 1 || p.Credits[0].Balance != 12 {
		t.Errorf("weekly %+v credits %+v", weekly, p.Credits)
	}
	if len(p.Notes) != 1 || p.Notes[0] != "catalog note" {
		t.Errorf("notes %q", p.Notes)
	}
}

func TestBuildLiveReadingBeatsLoggedSamples(t *testing.T) {
	a := codexAccount(usage.ReadingLive)
	a.Plan, a.Reading.Seen = "plus", now
	a.Reading.Windows = []usage.Window{{Label: usage.LabelFiveHour, Minutes: usage.SessionMinutes, Used: 0.2, Resets: now.Add(time.Hour)}}
	samples := []usage.LimitSample{{Time: now.Add(-time.Minute), Provider: "openai", Plan: "pro", Minutes: usage.WeekMinutes, UsedPercent: 70, Resets: now.Add(time.Hour)}}
	p := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{a}, Catalogs: []usage.PlanCatalog{codexCatalog()}, Samples: samples})[0]
	if p.State != usage.ReadingLive || !p.Seen.Equal(now) || p.Tier != "Plus" || len(p.Windows) != 1 || p.Windows[0].Used != 0.2 {
		t.Errorf("plan %+v", p)
	}
}

func TestBuildKeepsTheAccountsTierWhenSamplesDisagree(t *testing.T) {
	a := codexAccount(usage.ReadingOffline)
	a.Plan = "plus"
	samples := []usage.LimitSample{{Time: now, Provider: "openai", Plan: "pro", Minutes: usage.SessionMinutes, UsedPercent: 10, Resets: now.Add(time.Hour)}}
	p := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{a}, Catalogs: []usage.PlanCatalog{codexCatalog()}, Samples: samples})[0]
	if p.Tier != "Plus" || len(p.Windows) != 1 {
		t.Errorf("plan %+v", p)
	}
}

func TestBuildNoSamplesNoReading(t *testing.T) {
	p := Build(usage.PlanInput{Now: now, Pricer: dollarPricer{}, Accounts: []usage.Account{codexAccount(usage.ReadingOffline)}, Catalogs: []usage.PlanCatalog{codexCatalog()}})[0]
	if p.Tier != "plan" || len(p.Windows) != 0 || len(p.Options) != 0 || p.State != usage.ReadingOffline || len(p.Notes) != 0 {
		t.Errorf("plan %+v", p)
	}
}

func TestBuildClaudeFromLocalReadingKeptHistoryAndRejections(t *testing.T) {
	a := claudeAccount(0.4)
	a.Reading.State = usage.ReadingLocal
	history := []usage.LimitSample{
		weekSample("max", day(11, 13, 0), day(11, 14, 0), 50),
		weekSample("max", day(11, 6, 0), day(11, 7, 0), 20),
	}
	in := usage.PlanInput{Now: now, Pricer: dollarPricer{}, Catalogs: []usage.PlanCatalog{catalog()}, Accounts: []usage.Account{a},
		History: history, Events: trendInput().Events,
		Hits: []usage.LimitHit{{Time: day(11, 16, 0), Provider: "anthropic", Account: "anthropic/max", Kind: "five_hour", Minutes: usage.SessionMinutes, Resets: day(11, 16, 5)}}}
	p := Build(in)[0]
	if !p.Weeks[6].Known || !near(p.Weeks[6].Used, 0.5) || !near(p.Weeks[7].Used, 0.4) || p.Hits[usage.LabelFiveHour] != 1 || p.HitCount() != 1 {
		t.Errorf("weeks %+v hits %v", p.Weeks, p.Hits)
	}
	if !near(p.WeeklyValue, 200) || p.State != usage.ReadingLocal {
		t.Errorf("value %v notes %q", p.WeeklyValue, p.Notes)
	}
	// The same reading twice (once kept, once current) counts once.
	in.History = append(in.History, weekSample("max", now, day(11, 21, 0), 40))
	if q := Build(in)[0]; !near(q.WeeklyValue, p.WeeklyValue) {
		t.Errorf("duplicate reading changed the value: %v", q.WeeklyValue)
	}
}

func TestOnePlanDoesNotAbsorbUnrelatedUsage(t *testing.T) {
	a := account("p/work", "p", "max", usage.ReadingLive, now)
	index := newOwners([]usage.Account{a})
	for _, event := range []usage.Event{
		{Provider: "p", Billing: usage.BillingMetered},
		{Provider: "p", Billing: usage.BillingFree},
		{Provider: "p", Account: a.Key, Billing: usage.BillingMetered},
		{Provider: "q", Account: a.Key},
		{Provider: "p", Root: "other"},
	} {
		if ownsEvent(index, a, usage.PlanCatalog{}, event) {
			t.Errorf("assigned %+v to %s", event, a.Key)
		}
	}
	if index.ownsSample(a, usage.LimitSample{Provider: "p", Root: "other", Plan: "max"}) {
		t.Error("unresolved sample was assigned to the only subscription")
	}
	if got := accountHits(usage.PlanInput{Hits: []usage.LimitHit{
		{Provider: "p", Root: "other"}, {Provider: "p", Account: a.Key}, {Provider: "p"},
	}}, index, a); len(got) != 2 {
		t.Errorf("hits = %+v", got)
	}
}

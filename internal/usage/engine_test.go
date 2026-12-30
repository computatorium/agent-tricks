package usage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type fakeEvents struct {
	events      []Event
	generation  uint64
	scanChanged bool
	scanErr     error
	eventsCalls int
	saves       int
}

func (f *fakeEvents) Scan(context.Context, func(float64)) (bool, error) {
	return f.scanChanged, f.scanErr
}
func (f *fakeEvents) Events() []Event             { f.eventsCalls++; return f.events }
func (f *fakeEvents) Generation() uint64          { return f.generation }
func (f *fakeEvents) LimitSamples() []LimitSample { return nil }
func (f *fakeEvents) LimitHits() []LimitHit       { return nil }
func (f *fakeEvents) Harnesses() []HarnessStatus  { return []HarnessStatus{{ID: "claude"}} }
func (f *fakeEvents) Save() error                 { f.saves++; return nil }

type fakeAccounts struct {
	accounts     []Account
	version      uint64
	polls        int
	resolveCalls int
	bump         bool // Poll changes the accounts
}

func (f *fakeAccounts) Poll(context.Context, time.Time) {
	f.polls++
	if f.bump {
		f.version++
	}
}
func (f *fakeAccounts) Accounts() []Account { return f.accounts }
func (f *fakeAccounts) Resolve(harness, root, provider string) (string, Billing) {
	f.resolveCalls++
	if root == "/work" {
		return "anthropic/work", BillingSubscription
	}
	return "", BillingUnknown
}
func (f *fakeAccounts) Version() uint64         { return f.version }
func (f *fakeAccounts) History() []LimitSample  { return nil }
func (f *fakeAccounts) Catalogs() []PlanCatalog { return nil }

// countingPricer counts how often events are priced.
type countingPricer struct {
	Pricer
	costs atomic.Int64
}

func (c *countingPricer) Cost(e Event) (float64, Priced) { c.costs.Add(1); return c.Pricer.Cost(e) }

type engineFixture struct {
	events   *fakeEvents
	accounts *fakeAccounts
	pricer   *countingPricer
	plans    int
	clock    time.Time
	engine   *Engine
}

func newFixture(t *testing.T, mutate func(*EngineOptions)) *engineFixture {
	t.Helper()
	now := localNow()
	fx := &engineFixture{clock: now}
	fx.events = &fakeEvents{generation: 1, events: []Event{
		{Time: now.Add(-time.Minute), Harness: "claude", Root: "/work", Provider: "anthropic", Model: "claude-x", Input: 10, Session: "a"},
		{Time: now.Add(-time.Minute), Harness: "claude", Root: "/other", Provider: "anthropic", Account: "given", Billing: BillingMetered, Model: "claude-x", Input: 5, Session: "b"},
		{Time: now.Add(-time.Minute), Harness: "claude", Root: "/work", Provider: "anthropic", Model: "claude-x", Input: 1, Session: "c"},
	}}
	fx.accounts = &fakeAccounts{accounts: []Account{{Key: "anthropic/work", Label: "me@example.test", Provider: "anthropic", Kind: AccountSubscription}}, version: 1}
	fx.pricer = &countingPricer{Pricer: NewPricer(pricingTable(), now, time.Hour)}
	options := EngineOptions{
		Events: fx.events, Accounts: fx.accounts, Pricer: fx.pricer, Now: func() time.Time { return fx.clock },
		Plans: func(PlanInput) []Plan { fx.plans++; return []Plan{{Provider: "anthropic"}} },
	}
	if mutate != nil {
		mutate(&options)
	}
	fx.engine = NewEngine(options)
	return fx
}

func TestEngineResolvesAccountsWithoutChangingTheSource(t *testing.T) {
	fx := newFixture(t, nil)
	before := append([]Event(nil), fx.events.events...)
	snap := fx.engine.Snapshot(Filter{})
	for i := range before {
		if fx.events.events[i] != before[i] {
			t.Fatal("the source's events were modified")
		}
	}
	work := snap.Stats.Accounts["anthropic/work"]
	if work.Requests != 2 || work.Subscription != 11 || snap.Stats.Accounts["given"].Metered != 5 {
		t.Errorf("accounts %+v", snap.Stats.Accounts)
	}
	// Two events share a data directory and provider: one lookup; the third event needs none.
	if fx.accounts.resolveCalls != 1 {
		t.Errorf("Resolve called %d times, want 1", fx.accounts.resolveCalls)
	}
	if snap.Spend.SubscriptionValue != 11 || snap.Spend.Metered != 5 || len(snap.Plans) != 1 || len(snap.Accounts) != 1 || len(snap.Harnesses) != 1 {
		t.Errorf("snapshot %+v", snap.Spend)
	}
}

func TestSnapshotDoesNotAggregateAgainWhenNothingChanged(t *testing.T) {
	fx := newFixture(t, nil)
	first := fx.engine.Snapshot(Filter{})
	priced, reads := fx.pricer.costs.Load(), fx.events.eventsCalls
	second := fx.engine.Snapshot(Filter{})
	if fx.pricer.costs.Load() != priced || fx.events.eventsCalls != reads || second.Stats.Total != first.Stats.Total {
		t.Fatalf("second snapshot did work: %d pricings, %d reads", fx.pricer.costs.Load()-priced, fx.events.eventsCalls-reads)
	}
	fx.engine.Snapshot(Filter{Range: Range7d}) // a different filter aggregates, but plans stay
	if fx.pricer.costs.Load() == priced || fx.plans != 1 || fx.events.eventsCalls != reads {
		t.Errorf("other filter: pricings %d plans %d reads %d", fx.pricer.costs.Load(), fx.plans, fx.events.eventsCalls)
	}
	priced = fx.pricer.costs.Load()
	fx.clock = fx.clock.Add(time.Second)
	fx.engine.Snapshot(Filter{Range: Range7d})
	if fx.pricer.costs.Load() == priced || fx.plans != 1 {
		t.Error("a new second must refresh the figures but not rebuild plans")
	}
	fx.clock = fx.clock.Add(time.Minute)
	fx.engine.Snapshot(Filter{Range: Range7d})
	if fx.plans != 2 {
		t.Errorf("plans rebuilt %d times after a minute, want 2", fx.plans)
	}
}

func TestSnapshotFollowsChangesInLogsAndAccounts(t *testing.T) {
	fx := newFixture(t, nil)
	fx.engine.Snapshot(Filter{})
	fx.events.events = append(append([]Event(nil), fx.events.events...), Event{Time: fx.clock.Add(-time.Second), Harness: "claude", Root: "/work", Provider: "anthropic", Model: "claude-x", Input: 100, Session: "d"})
	fx.events.generation++
	if got := fx.engine.Snapshot(Filter{}).Stats.Total.Requests; got != 4 {
		t.Errorf("requests %d after the logs changed", got)
	}
	fx.accounts.accounts = []Account{{Key: "anthropic/work", Label: "renamed", Provider: "anthropic", Kind: AccountSubscription}}
	fx.accounts.version++
	if got := fx.engine.Snapshot(Filter{Accounts: []string{"renamed"}}).Stats.Total.Requests; got != 3 {
		t.Errorf("requests %d matching the new label", got)
	}
}

func TestSnapshotMatchesAccountLabels(t *testing.T) {
	fx := newFixture(t, nil)
	filter, err := ParseFilter("account:me@example")
	if err != nil {
		t.Fatal(err)
	}
	if got := fx.engine.Snapshot(filter).Stats.Total.Requests; got != 2 {
		t.Errorf("label filter selected %d requests, want 2", got)
	}
}

func TestEngineWithoutAccounts(t *testing.T) {
	fx := newFixture(t, func(o *EngineOptions) { o.Accounts = nil; o.Plans = nil })
	snap := fx.engine.Snapshot(Filter{})
	if snap.Stats.Total.Requests != 3 || snap.Plans != nil || snap.Accounts != nil {
		t.Errorf("%+v", snap.Stats.Total)
	}
	if _, err := fx.engine.Refresh(context.Background(), nil); err != nil {
		t.Error(err)
	}
}

func TestRefresh(t *testing.T) {
	tests := []struct {
		name    string
		scan    bool
		bump    bool
		scanErr error
		changed bool
		wantErr bool
	}{
		{"nothing new", false, false, nil, false, false},
		{"logs changed", true, false, nil, true, false},
		{"accounts changed", false, true, nil, true, false},
		{"scan failed", false, false, errors.New("disk"), false, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fx := newFixture(t, nil)
			fx.events.scanChanged, fx.events.scanErr, fx.accounts.bump = test.scan, test.scanErr, test.bump
			changed, err := fx.engine.Refresh(context.Background(), nil)
			if changed != test.changed || (err != nil) != test.wantErr || (err != nil && !errors.Is(err, test.scanErr)) {
				t.Fatalf("changed %v err %v", changed, err)
			}
			if wantPolls := map[bool]int{true: 0, false: 1}[test.wantErr]; fx.accounts.polls != wantPolls {
				t.Errorf("polls %d", fx.accounts.polls)
			}
		})
	}
}

func budgetOptions(o *EngineOptions) {
	o.Budgets = BudgetConfig{Limits: map[BudgetPeriod]float64{BudgetDaily: 20}, WarnPercent: 50, Basis: BudgetValue}
}

func TestAlertsInMemoryWhenCacheIsOff(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("AX_CACHE_DIR", cache)
	fx := newFixture(t, budgetOptions) // 16 of 20: past the 50% warning only
	if alerts := fx.engine.Alerts(); len(alerts) != 1 || alerts[0].Percent != 50 || alerts[0].Status.Period != BudgetDaily {
		t.Fatalf("first call %+v", alerts)
	}
	if alerts := fx.engine.Alerts(); len(alerts) != 0 {
		t.Errorf("repeated %+v", alerts)
	}
	fx.events.events = append(append([]Event(nil), fx.events.events...), Event{Time: fx.clock.Add(-time.Second), Provider: "anthropic", Model: "claude-x", Input: 10, Billing: BillingMetered})
	fx.events.generation++
	if alerts := fx.engine.Alerts(); len(alerts) != 1 || alerts[0].Percent != 100 {
		t.Errorf("limit %+v", alerts)
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Errorf("UseCache=false wrote %v", entries)
	}
}

func TestAlertsSharedThroughTheCacheFile(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("AX_CACHE_DIR", cache)
	first := newFixture(t, func(o *EngineOptions) { budgetOptions(o); o.UseCache = true })
	if alerts := first.engine.Alerts(); len(alerts) != 1 {
		t.Fatalf("%+v", alerts)
	}
	if _, err := os.Stat(filepath.Join(cache, "usage", SeenCacheName)); err != nil {
		t.Fatal(err)
	}
	second := newFixture(t, func(o *EngineOptions) { budgetOptions(o); o.UseCache = true })
	if alerts := second.engine.Alerts(); len(alerts) != 0 {
		t.Errorf("another process raised the same alert again: %+v", alerts)
	}
}

func TestClose(t *testing.T) {
	for _, useCache := range []bool{true, false} {
		fx := newFixture(t, func(o *EngineOptions) { o.UseCache = useCache })
		if err := fx.engine.Close(); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{true: 1, false: 0}[useCache]; fx.events.saves != want {
			t.Errorf("UseCache=%v saved %d times", useCache, fx.events.saves)
		}
	}
}

func TestAlertsUseTheInjectedCacheDir(t *testing.T) {
	injected := t.TempDir()
	fx := newFixture(t, func(o *EngineOptions) { budgetOptions(o); o.UseCache = true; o.CacheDir = injected })
	if alerts := fx.engine.Alerts(); len(alerts) != 1 {
		t.Fatalf("%+v", alerts)
	}
	if _, err := os.Stat(filepath.Join(injected, SeenCacheName)); err != nil {
		t.Fatal(err)
	}
}

func TestPlansRebuildPerPoll(t *testing.T) {
	for _, test := range []struct {
		name  string
		poll  time.Duration
		step  time.Duration
		wants int
	}{
		{"default is a minute", 0, 59 * time.Second, 1},
		{"default after a minute", 0, time.Minute, 2},
		{"short poll", 10 * time.Second, 10 * time.Second, 2},
		{"within a long poll", 5 * time.Minute, 2 * time.Minute, 1},
		{"after a long poll", 5 * time.Minute, 5 * time.Minute, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			fx := newFixture(t, func(o *EngineOptions) { o.Poll = test.poll })
			// Start on a poll boundary so the step alone decides whether one is crossed.
			fx.clock = fx.clock.Truncate(max(test.poll, time.Minute))
			fx.engine.Snapshot(Filter{})
			fx.clock = fx.clock.Add(test.step)
			fx.engine.Snapshot(Filter{})
			if fx.plans != test.wants {
				t.Errorf("plans built %d times, want %d", fx.plans, test.wants)
			}
		})
	}
}

func TestFactsStaleFollowsTheSetting(t *testing.T) {
	var asked []time.Time
	stale := false
	fx := newFixture(t, func(o *EngineOptions) {
		o.FactsStale = func(at time.Time) bool { asked = append(asked, at); return stale }
	})
	if fx.engine.Snapshot(Filter{}).FactsStale {
		t.Error("facts reported stale while the setting says fresh")
	}
	stale = true
	fx.clock = fx.clock.Add(time.Second)
	if !fx.engine.Snapshot(Filter{}).FactsStale || len(asked) != 2 || !asked[1].Equal(fx.clock) {
		t.Errorf("stale not followed: asked %v", asked)
	}
	if newFixture(t, nil).engine.Snapshot(Filter{}).FactsStale {
		t.Error("without a setting facts are never stale")
	}
}

type loginLimits struct {
	*fakeEvents
	hits []LimitHit
}

func (f loginLimits) LimitHits() []LimitHit { return f.hits }

func TestPlanInputsResolveRejectionsLikeRequests(t *testing.T) {
	original := []LimitHit{
		{Provider: "anthropic", Harness: "claude", Root: "/work"},
		{Provider: "anthropic", Harness: "claude", Root: "/other"},
		{Provider: "anthropic", Harness: "claude", Root: "/work", Account: "given"},
	}
	var resolved []LimitHit
	fx := newFixture(t, func(opts *EngineOptions) {
		opts.Events = loginLimits{opts.Events.(*fakeEvents), original}
		opts.Plans = func(in PlanInput) []Plan { resolved = in.Hits; return nil }
	})
	fx.engine.Snapshot(Filter{})
	if len(resolved) != 3 || resolved[0].Account != "anthropic/work" || resolved[1].Account != "" || resolved[2].Account != "given" || original[0].Account != "" {
		t.Fatalf("resolved %+v, source %+v", resolved, original)
	}
}

func TestTeamWindowsReusePlanAnalysisWithoutPricingAReport(t *testing.T) {
	fx := newFixture(t, nil)
	if len(fx.engine.Plans()) != 1 || fx.pricer.costs.Load() != 0 {
		t.Fatal("reading plan windows priced the usage report")
	}
	fx.engine.Snapshot(Filter{})
	if len(fx.engine.Plans()) != 1 || fx.plans != 1 {
		t.Errorf("plan analysis ran %d times", fx.plans)
	}
}

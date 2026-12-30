package usage

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// EngineOptions configure NewEngine.
type EngineOptions struct {
	Events   EventSource
	Accounts AccountSource // may be nil
	Pricer   Pricer
	Budgets  BudgetConfig
	Offline  bool
	UseCache bool // keep alert state on disk, and save the usage cache on Close
	// CacheDir is where the alert record lives; empty means CacheDir().
	CacheDir string
	// GiftedResetPath is optional durable user state, independent of cache use.
	GiftedResetPath string
	// Plans builds the subscription plans; plan.Build is injected by the
	// caller because this package cannot import plan. Nil means no plans.
	Plans func(PlanInput) []Plan
	// Poll is how often plans are rebuilt, the account poll interval from
	// usage.poll; zero or less means once a minute.
	Poll time.Duration
	// FactsStale says whether provider and plan facts are too old on a day;
	// nil means they never are.
	FactsStale func(time.Time) bool
	Now        func() time.Time // nil means time.Now
}

// Engine is the one entry point commands and the dashboard use: it scans
// logs, polls accounts, and answers snapshots without redoing work when
// nothing changed.
type Engine struct {
	opts EngineOptions

	mu sync.Mutex
	// resolved is the source's events with Account and Billing filled in.
	resolved     []Event
	resolvedFor  resolveKey
	identities   map[identityKey]identity
	labels       map[string]string
	shared       sharedState
	snapshot     Snapshot
	snapshotFor  snapshotKey
	hasSnapshot  bool
	ledger       alertLedger
	giftedResets []GiftedReset
}

type resolveKey struct {
	generation uint64
	accounts   uint64
	set        bool
}

type identityKey struct{ harness, root, provider string }

type identity struct {
	key     string
	billing Billing
}

type snapshotKey struct {
	resolveKey
	filter string
	second int64
}

// sharedState is what does not depend on the filter.
type sharedState struct {
	plans      []Plan
	plansFor   sharedKey
	budgets    []BudgetStatus
	forecast   Forecast
	budgetsFor sharedKey
}

type sharedKey struct {
	resolveKey
	tick int64 // the poll interval for plans, the second for budgets
	set  bool
}

// NewEngine creates an engine. Call Refresh before the first Snapshot.
func NewEngine(o EngineOptions) *Engine {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Engine{opts: o, ledger: alertLedger{}}
}

// Refresh reads new and changed log files and polls the accounts. changed
// reports whether anything a Snapshot shows may differ.
func (e *Engine) Refresh(ctx context.Context, progress func(float64)) (changed bool, err error) {
	return e.refresh(ctx, progress, true)
}

// RefreshLocal prepares log usage and its billing identities without waiting
// for a provider request. Offline trackers still record local limit history.
func (e *Engine) RefreshLocal(ctx context.Context, progress func(float64)) (bool, error) {
	changed, err := e.refresh(ctx, progress, e.opts.Offline)
	if err == nil && ctx.Err() == nil {
		e.mu.Lock()
		e.events(e.currentKey())
		e.mu.Unlock()
	}
	return changed, err
}

func (e *Engine) refresh(ctx context.Context, progress func(float64), pollAccounts bool) (bool, error) {
	changed, err := e.opts.Events.Scan(ctx, progress)
	if err != nil {
		return changed, fmt.Errorf("scan session logs: %w", err)
	}
	if pollAccounts && e.RefreshAccounts(ctx) {
		changed = true
	}
	pricesChanged, err := e.refreshPrices()
	if err != nil {
		return changed, err
	}
	resetsChanged, err := e.refreshGiftedResets()
	return changed || pricesChanged || resetsChanged, err
}

// RefreshAccounts updates the tracker separately from event ingestion. Its
// network calls run outside the locks used to read account identities.
func (e *Engine) RefreshAccounts(ctx context.Context) bool {
	if e.opts.Accounts == nil {
		return false
	}
	before := e.opts.Accounts.Version()
	e.opts.Accounts.Poll(ctx, e.opts.Now())
	return e.opts.Accounts.Version() != before
}

func (e *Engine) refreshGiftedResets() (bool, error) {
	if e.opts.GiftedResetPath == "" || e.opts.Plans == nil {
		return false, nil
	}
	resets, err := ReadGiftedResets(e.opts.GiftedResetPath)
	if err != nil {
		return false, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if slices.EqualFunc(e.giftedResets, resets, func(a, b GiftedReset) bool {
		return a.Account == b.Account && a.Window == b.Window && a.At.Equal(b.At)
	}) {
		return false, nil
	}
	e.giftedResets = resets
	e.hasSnapshot, e.shared.plansFor.set = false, false
	return true, nil
}

// Close saves the usage cache.
func (e *Engine) Close() error {
	if !e.opts.UseCache {
		return nil
	}
	if err := e.opts.Events.Save(); err != nil {
		return fmt.Errorf("save usage cache: %w", err)
	}
	return nil
}

func (e *Engine) currentKey() resolveKey {
	key := resolveKey{generation: e.opts.Events.Generation(), set: true}
	if e.opts.Accounts != nil {
		key.accounts = e.opts.Accounts.Version()
	}
	return key
}

// accounts returns the account list, or nil.
func (e *Engine) accounts() []Account {
	if e.opts.Accounts == nil {
		return nil
	}
	return e.opts.Accounts.Accounts()
}

// labelOf maps an account key to its label.
func (e *Engine) labelOf(key string) string { return e.labels[key] }

// events returns the source's events with Account and Billing filled in
// where they are missing, rebuilt only when the logs or accounts changed. The
// slice the source returned is never modified.
func (e *Engine) events(key resolveKey) []Event {
	if e.resolvedFor == key {
		return e.resolved
	}
	source := e.opts.Events.Events()
	e.identities = map[identityKey]identity{}
	e.labels = map[string]string{}
	for _, a := range e.accounts() {
		e.labels[a.Key] = a.Display()
	}
	e.resolved, e.resolvedFor = source, key
	if e.opts.Accounts == nil {
		return source
	}
	var filled []Event
	for i, ev := range source {
		if ev.Account != "" && billingKnown(ev.Billing) {
			continue
		}
		if filled == nil {
			filled = append(make([]Event, 0, len(source)), source...)
		}
		who := e.identify(ev)
		if ev.Account == "" {
			filled[i].Account = who.key
		}
		if !billingKnown(ev.Billing) {
			filled[i].Billing = who.billing
		}
	}
	if filled != nil {
		e.resolved = filled
	}
	return e.resolved
}

// billingKnown reports whether a log already proved who pays; logs that cannot
// say leave BillingUnknown, which the account's kind then replaces.
func billingKnown(b Billing) bool { return b != "" && b != BillingUnknown }

// identify names the account behind an event, once per harness, data
// directory and provider.
func (e *Engine) identify(ev Event) identity {
	key := identityKey{ev.Harness, ev.Root, ev.Provider}
	who, found := e.identities[key]
	if !found {
		who.key, who.billing = e.opts.Accounts.Resolve(ev.Harness, ev.Root, ev.Provider)
		e.identities[key] = who
	}
	return who
}

// Snapshot is everything a card, a JSON document or a dashboard frame shows
// for a filter. Asking again in the same second with nothing changed returns
// the earlier result without aggregating again.
func (e *Engine) Snapshot(f Filter) Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.opts.Now()
	key := snapshotKey{e.currentKey(), f.String(), now.Unix()}
	if e.hasSnapshot && e.snapshotFor == key {
		return e.snapshot
	}
	events := e.events(key.resolveKey)
	accounts := e.accounts()
	catalogs := e.catalogs()
	// The three passes over the events are independent and read only, so they
	// run side by side; the pricer's memo is safe for concurrent use.
	var shared sharedState
	var stats Stats
	var spend Spend
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		stats = AggregateWith(events, e.opts.Pricer, f, now, e.labelOf)
	}()
	go func() {
		defer wait.Done()
		spend = ComputeSpend(events, e.opts.Pricer, f, accounts, catalogs, now, e.labelOf)
	}()
	shared = e.sharedFor(key.resolveKey, events, accounts, catalogs, now)
	wait.Wait()
	snap := Snapshot{
		Now: now, Filter: f, Stats: stats, Spend: spend,
		Plans:     shared.plans,
		Accounts:  accounts,
		Harnesses: e.opts.Events.Harnesses(),
		Budgets:   shared.budgets,
		Forecast:  shared.forecast,
		Prices:    e.opts.Pricer.Status(),
		Offline:   e.opts.Offline,
	}
	snap.FactsStale = e.opts.FactsStale != nil && e.opts.FactsStale(now)
	e.snapshot, e.snapshotFor, e.hasSnapshot = snap, key, true
	return snap
}

func (e *Engine) catalogs() []PlanCatalog {
	if e.opts.Accounts == nil {
		return nil
	}
	return e.opts.Accounts.Catalogs()
}

// Plans reads the subscription windows without pricing a second usage report.
func (e *Engine) Plans() []Plan {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := e.currentKey()
	e.updatePlans(key, e.events(key), e.accounts(), e.catalogs(), e.opts.Now())
	return e.shared.plans
}

func (e *Engine) updatePlans(key resolveKey, events []Event, accounts []Account, catalogs []PlanCatalog, now time.Time) {
	poll := e.opts.Poll
	if poll <= 0 {
		poll = time.Minute
	}
	minute := sharedKey{key, now.UnixNano() / poll.Nanoseconds(), true}
	if e.opts.Plans != nil && e.shared.plansFor != minute {
		input := PlanInput{
			Events: events, Pricer: e.opts.Pricer, Accounts: accounts, Catalogs: catalogs, Now: now,
			Samples: e.limitSamples(), Hits: e.limitHits(), GiftedResets: e.giftedResets,
		}
		if e.opts.Accounts != nil {
			input.History = e.opts.Accounts.History()
		}
		e.shared.plans, e.shared.plansFor = e.opts.Plans(input), minute
	}
}

// Plans, budgets and the forecast do not depend on the filter.
func (e *Engine) sharedFor(key resolveKey, events []Event, accounts []Account, catalogs []PlanCatalog, now time.Time) sharedState {
	e.updatePlans(key, events, accounts, catalogs, now)
	second := sharedKey{key, now.Unix(), true}
	if e.shared.budgetsFor != second {
		e.shared.budgets = BudgetStatuses(events, e.opts.Pricer, e.opts.Budgets, now)
		e.shared.forecast = ComputeForecast(events, e.opts.Pricer, e.opts.Budgets.Basis, now)
		e.shared.budgetsFor = second
	}
	return e.shared
}

func (e *Engine) limitAccount(current, harness, root, provider string) string {
	if current != "" || harness == "" || root == "" || e.opts.Accounts == nil {
		return current
	}
	return e.identify(Event{Harness: harness, Root: root, Provider: provider}).key
}

func (e *Engine) limitSamples() []LimitSample {
	samples := slices.Clone(e.opts.Events.LimitSamples())
	for i, s := range samples {
		samples[i].Account = e.limitAccount(s.Account, s.Harness, s.Root, s.Provider)
	}
	return samples
}

func (e *Engine) limitHits() []LimitHit {
	hits := slices.Clone(e.opts.Events.LimitHits())
	for i, h := range hits {
		hits[i].Account = e.limitAccount(h.Account, h.Harness, h.Root, h.Provider)
	}
	return hits
}

// Alerts returns the budget thresholds crossed since the last call, each once
// per period. With UseCache the record lives in the usage cache directory and
// is shared by every ax process; otherwise it is kept in memory only.
func (e *Engine) Alerts() []BudgetAlert {
	if !slices.ContainsFunc(BudgetPeriods(), func(p BudgetPeriod) bool { return e.opts.Budgets.Limits[p] > 0 }) {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.opts.Now()
	events := e.events(e.currentKey())
	statuses := BudgetStatuses(events, e.opts.Pricer, e.opts.Budgets, now)
	warn := e.opts.Budgets.WarnPercent
	if e.opts.UseCache {
		dir := e.opts.CacheDir
		if dir == "" {
			var err error
			if dir, err = CacheDir(); err != nil {
				return nil // no cache directory: alerts stay quiet rather than repeat
			}
		}
		alerts, err := BudgetAlerts(statuses, warn, filepath.Join(dir, SeenCacheName))
		if err != nil {
			return nil // as above: a notification that repeats is worse than one that is missed
		}
		return alerts
	}
	alerts, updated := newAlerts(statuses, warn, e.ledger)
	e.ledger = updated
	return alerts
}

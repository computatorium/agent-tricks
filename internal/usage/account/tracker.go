// Package account finds the logins and API keys ax can see and asks each
// provider's own endpoints what they say: limit windows, credits, balances and
// billed cost. Credentials are read only from where each tool keeps them, sent
// only to their provider's registered host, and never stored or logged.
package account

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"agenttricks/internal/provider"
	"agenttricks/internal/usage"
)

// DefaultPoll is how often accounts are queried when Options.Poll is zero.
const DefaultPoll = 60 * time.Second

// Directory identifies a managed harness login without reading a credential.
type Directory struct{ Harness, Path string }

type Login struct{ ID, Nickname string }

// Options configure a Tracker. Everything that touches the machine is
// injectable so tests need no real home directory, network or keychain.
type Options struct {
	Home      string
	Env       func(string) string
	GOOS      string
	Client    *http.Client                                             // nil: refuses redirects, 8 s timeout
	BaseURL   map[string]string                                        // provider ID → base URL; tests only
	Run       func(ctx context.Context, argv []string) ([]byte, error) // macOS keychain lookup
	Now       func() time.Time
	Offline   bool
	Enabled   bool          // the usage.accounts setting; false behaves like Offline for queries
	Poll      time.Duration // usage.poll
	CacheDir  string
	UseCache  bool
	ExtraDirs map[string][]string // usage.dirs: harness → more data directories
	Logins    map[Directory]Login
	ExtraKeys map[string][]string // usage.keys: provider → more variable names; from the user-level configuration only
	// Has says whether an environment variable is set without reading its
	// value. Nil: os.LookupEnv when Env is nil, else Env's value is non-empty.
	Has func(string) bool
}

// Tracker implements usage.AccountSource.
type Tracker struct {
	opts   Options
	client *http.Client
	run    func(ctx context.Context, argv []string) ([]byte, error)
	poll   time.Duration

	mu       sync.Mutex
	sources  []source
	found    bool
	readings map[string]usage.Reading // last successful query by account key
	plans    map[string]string
	errs     map[string]string
	checked  time.Time
	version  uint64
	history  *history
	resolved map[resolveKey]resolution

	extraKeys map[string][]string // ExtraKeys without the names another provider claims
	refused   []string
}

var _ usage.AccountSource = (*Tracker)(nil)

// NewTracker returns a Tracker that has read nothing yet.
func NewTracker(o Options) *Tracker {
	if o.Has == nil {
		if o.Env == nil {
			o.Has = func(name string) bool { _, ok := os.LookupEnv(name); return ok }
		} else {
			env := o.Env
			o.Has = func(name string) bool { return env(name) != "" }
		}
	}
	if o.Env == nil {
		o.Env = os.Getenv
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll <= 0 {
		o.Poll = DefaultPoll
	}
	run := o.Run
	if run == nil {
		run = defaultRun
	}
	extra, refused := map[string][]string{}, []string(nil)
	for _, id := range slices.Sorted(maps.Keys(o.ExtraKeys)) {
		for _, name := range o.ExtraKeys[id] {
			if claimedByOther(id, name) {
				refused = append(refused, id+"="+name)
				continue
			}
			extra[id] = append(extra[id], name)
		}
	}
	return &Tracker{opts: o, extraKeys: extra, refused: refused, client: refuseRedirects(o.Client), run: run, poll: o.Poll,
		readings: map[string]usage.Reading{}, plans: map[string]string{}, errs: map[string]string{},
		history:  newHistory(o.CacheDir, o.UseCache),
		resolved: map[resolveKey]resolution{}}
}

// has says whether the variable is set, without reading its value.
func (t *Tracker) has(name string) bool { return t.opts.Has(name) }

func (t *Tracker) querying() bool { return !t.opts.Offline && t.opts.Enabled }

// ensureSources discovers accounts once; a later Poll that queries finds them again.
func (t *Tracker) ensureSources() {
	if !t.found {
		t.sources, t.found = t.discover(), true
	}
}

// Poll queries each account unless offline, disabled, or polled within the
// poll interval; a failed attempt counts, so failures are not retried faster.
func (t *Tracker) Poll(ctx context.Context, now time.Time) {
	if now.IsZero() {
		now = t.opts.Now()
	}
	t.mu.Lock()
	t.ensureSources()
	t.noteLocal()
	if !t.querying() || !t.checked.IsZero() && now.Sub(t.checked) < t.poll {
		t.mu.Unlock()
		return
	}
	t.checked = now
	t.sources, t.found = t.discover(), true
	sources := slices.Clone(t.sources)
	t.mu.Unlock()

	results := make([]queried, len(sources))
	var wg sync.WaitGroup
	for i, src := range sources {
		if src.query == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			queryCtx, cancel := context.WithTimeout(ctx, requestTimeout)
			defer cancel()
			results[i].got, results[i].err = src.query(queryCtx, now)
		}()
	}
	wg.Wait()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.apply(sources, results, now)
}

type queried struct {
	got fetched
	err error
}

// apply stores the results: a success replaces the held reading, a failure
// keeps it and remembers why.
func (t *Tracker) apply(sources []source, results []queried, now time.Time) {
	before := t.snapshot()
	for i, src := range sources {
		key := src.account.Key
		switch {
		case src.query == nil:
		case results[i].err != nil:
			t.errs[key] = failureText(results[i].err)
		default:
			reading := results[i].got.reading
			if reading.State == "" {
				reading.State, reading.Seen = usage.ReadingLive, now
			}
			t.readings[key] = reading
			delete(t.errs, key)
			if plan := results[i].got.plan; plan != "" {
				t.plans[key] = plan
			}
			t.keep(src.account, t.plans[key], reading)
		}
	}
	if !reflect.DeepEqual(before, t.snapshot()) {
		t.version++
	}
}

func failureText(err error) string {
	var unavailable Unavailable
	if errors.As(err, &unavailable) {
		return unavailable.Message
	}
	return "account query could not be made"
}

// keep records a subscription reading's windows in the history. A write failure
// loses only history, so it is not worth failing a poll for.
func (t *Tracker) keep(account usage.Account, plan string, reading usage.Reading) {
	if account.Kind == usage.AccountSubscription && (reading.State == usage.ReadingLive || reading.State == usage.ReadingLocal) {
		if plan == "" {
			plan = account.Plan
		}
		_ = t.history.record(account, plan, reading.Seen, reading.Windows)
	}
}

type tracked struct {
	Readings map[string]usage.Reading
	Plans    map[string]string
	Errs     map[string]string
}

func (t *Tracker) snapshot() tracked {
	return tracked{cloneMap(t.readings), cloneMap(t.plans), cloneMap(t.errs)}
}

func cloneMap[V any](m map[string]V) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// noteLocal records cached Claude readings in the history and bumps the
// version when one changed. It opens no credential.
func (t *Tracker) noteLocal() {
	for _, src := range t.sources {
		if src.local == nil {
			continue
		}
		if cached, ok := src.local(); ok {
			t.history.load()
			before := t.history.generation
			t.keep(src.account, cached.planName(), cached.reading())
			if t.history.generation != before {
				t.version++
			}
		}
	}
}

// Accounts returns every account with its latest reading.
func (t *Tracker) Accounts() []usage.Account {
	now := t.opts.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureSources()
	out := make([]usage.Account, len(t.sources))
	for i, src := range t.sources {
		account := src.account
		if plan := t.plans[account.Key]; plan != "" && !t.isCatalogKey(account.Provider, account.Plan) {
			account.Plan = plan
		}
		account.Reading = expire(t.reading(src), now)
		out[i] = account
	}
	return out
}

// reading picks what to show for one source, best evidence first.
func (t *Tracker) reading(src source) usage.Reading {
	key := src.account.Key
	if src.query == nil {
		return src.idle
	}
	held, haveHeld := t.readings[key]
	failure := t.errs[key]
	if haveHeld && failure != "" && held.State == usage.ReadingLive {
		held.State, held.Error = usage.ReadingStale, failure
		return held
	}
	if haveHeld {
		return held
	}
	if src.local != nil {
		if cached, ok := src.local(); ok {
			reading := cached.reading()
			reading.Error = failure
			return reading
		}
	}
	switch {
	case !t.querying():
		return usage.Reading{State: usage.ReadingOffline}
	default:
		return usage.Reading{State: usage.ReadingUnavailable, Error: failure}
	}
}

// expire shows a window as unused once its reset time has passed.
func expire(reading usage.Reading, now time.Time) usage.Reading {
	reading.Windows = slices.Clone(reading.Windows)
	for i, w := range reading.Windows {
		if !w.Resets.IsZero() && !w.Resets.After(now) {
			reading.Windows[i].Used = 0
		}
	}
	return reading
}

// Version increases whenever Accounts would return something different.
func (t *Tracker) Version() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.version
}

// History returns subscription limit readings kept across runs, oldest first.
func (t *Tracker) History() []usage.LimitSample {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.history.all()
}

// Catalogs returns the subscription tiers every provider publishes.
func (t *Tracker) Catalogs() []usage.PlanCatalog { return provider.Catalogs() }

// claudeLocal reads Claude Code's cached usage from its config file, parsing
// again only when the file changed.
func (t *Tracker) claudeLocal(path string) func() (cachedClaude, bool) {
	var stamp [2]int64
	var cached cachedClaude
	var ok bool
	return func() (cachedClaude, bool) {
		info, err := os.Stat(path)
		if err != nil {
			stamp, cached, ok = [2]int64{}, cachedClaude{}, false
			return cached, ok
		}
		if now := [2]int64{info.Size(), info.ModTime().UnixNano()}; now != stamp {
			stamp = now
			cached, ok = parseClaudeConfig(readClaudeConfig(path))
		}
		return cached, ok
	}
}

// isCatalogKey says whether plan is the key of a tier in the provider's catalog.
func (t *Tracker) isCatalogKey(providerID, plan string) bool {
	info, ok := provider.Lookup(providerID)
	if !ok || info.Catalog == nil || plan == "" {
		return false
	}
	return slices.ContainsFunc(info.Catalog.Tiers, func(tier usage.Tier) bool { return tier.Key == plan })
}

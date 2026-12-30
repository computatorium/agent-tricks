package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"agenttricks/internal/login"
	"agenttricks/internal/notify"
	"agenttricks/internal/provider"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/account"
	"agenttricks/internal/usage/logs"
	"agenttricks/internal/usage/plan"
)

// Session is the logs store, account tracker, pricer and engine built from
// one Config. It is safe for one goroutine to Refresh while another asks for
// Snapshots.
type Session struct {
	mu      sync.RWMutex // guards the fields below; Reconfigure replaces them
	cfg     Config
	engine  *usage.Engine
	tracker *account.Tracker
}

// Open builds a session. It reads no logs and makes no request: call Refresh.
func Open(c Config) (*Session, error) {
	s := &Session{}
	if err := s.build(c); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Session) build(c Config) error {
	if err := provider.Check(); err != nil {
		return err
	}
	c, err := c.withDefaults()
	if err != nil {
		return err
	}
	extraDirs, err := ParseDirs(c.Dirs)
	if err != nil {
		return err
	}
	logins := mergeLogins(c, extraDirs)
	extraKeys, err := ParseKeys(c.Keys)
	if err != nil {
		return err
	}
	store, err := logs.Open(logs.Options{
		Home: c.Home, Env: c.Env, LookPath: c.LookPath, GOOS: c.GOOS, CacheDir: c.CacheDir,
		LiveScan: c.LiveScan, Now: c.Now, UseCache: c.UseCache, Harnesses: c.Harnesses, ExtraDirs: extraDirs,
	})
	if err != nil {
		return fmt.Errorf("open session logs: %w", err)
	}
	querying := c.Accounts && !c.Offline
	tracker := account.NewTracker(account.Options{
		Home: c.Home, Env: c.Env, Has: c.Has, GOOS: c.GOOS, Client: c.Client, Run: c.Run, Now: c.Now,
		Offline: !querying, Enabled: querying, Poll: c.Poll, CacheDir: c.CacheDir, UseCache: c.UseCache,
		ExtraDirs: extraDirs, Logins: logins, ExtraKeys: extraKeys,
	})
	pricer, err := usage.DefaultPricer(c.Now(), c.StaleAfter)
	if err != nil {
		return fmt.Errorf("load the price table: %w", err)
	}
	engine := usage.NewEngine(usage.EngineOptions{
		Events: store, Accounts: tracker, Pricer: pricer, Budgets: c.Budgets,
		Offline: !querying, UseCache: c.UseCache, Plans: plan.Build, Now: c.Now, CacheDir: c.CacheDir,
		GiftedResetPath: c.ResetPath,
		Poll:            c.Poll, FactsStale: func(now time.Time) bool { return provider.Stale(now, c.FactsStaleAfter) },
	})
	s.mu.Lock()
	s.cfg, s.engine, s.tracker = c, engine, tracker
	s.mu.Unlock()
	return nil
}

// Keep the stable login ID with its directory. Two harnesses can use the
// same path and renaming a login must not reassign its charges.
func mergeLogins(c Config, extra map[string][]string) map[account.Directory]account.Login {
	logins := c.Logins
	if logins == nil {
		manager, err := login.New(login.Options{Home: c.Home, GOOS: c.GOOS})
		if err != nil {
			return nil
		}
		logins = manager
	}
	registered, err := logins.UsageAccounts()
	if err != nil {
		return nil // a broken registry cannot prevent scanning default logs
	}
	byDir := make(map[account.Directory]account.Login, len(registered))
	for _, entry := range registered {
		if entry.Dir == "" {
			continue
		}
		if !entry.Default() && !slices.Contains(extra[entry.Harness], entry.Dir) {
			extra[entry.Harness] = append(extra[entry.Harness], entry.Dir)
		}
		key := account.Directory{Harness: entry.Harness, Path: entry.Dir}
		byDir[key] = account.Login{ID: entry.ID, Nickname: entry.Nickname}
	}
	return byDir
}

func (s *Session) current() *usage.Engine {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.engine
}

// Config is the configuration the session was last built from.
func (s *Session) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Refresh reads new log lines and polls the accounts. progress, if not nil,
// receives the fraction of pending log bytes read.
func (s *Session) Refresh(ctx context.Context, progress func(float64)) (changed bool, err error) {
	return s.current().Refresh(ctx, progress)
}

// RefreshLocal scans dashboard logs and prepares their account identities.
func (s *Session) RefreshLocal(ctx context.Context, progress func(float64)) (bool, error) {
	return s.current().RefreshLocal(ctx, progress)
}

// RefreshAccounts polls providers for the live dashboard.
func (s *Session) RefreshAccounts(ctx context.Context) bool {
	return s.current().RefreshAccounts(ctx)
}

// Snapshot is everything a card, a document or a dashboard frame shows.
func (s *Session) Snapshot(f usage.Filter) usage.Snapshot { return s.current().Snapshot(f) }

// Plans returns the same account windows used by the usage report.
func (s *Session) Plans() []usage.Plan { return s.current().Plans() }

// Reconfigure saves the cache and rebuilds the session from a new Config,
// for settings that change while the dashboard runs. The logs are read again
// from the cache, so only files that changed are parsed.
func (s *Session) Reconfigure(c Config) error {
	if err := s.Close(); err != nil {
		return err
	}
	return s.build(c)
}

// Close saves the usage cache.
func (s *Session) Close() error { return s.current().Close() }

// RaiseAlerts sends one notification for each budget threshold crossed since
// the last call. A failed notification is returned, joined, and never stops
// the others: the caller shows it as a dim note.
func (s *Session) RaiseAlerts(ctx context.Context, send func(context.Context, notify.Message) error) ([]usage.BudgetAlert, error) {
	alerts := s.current().Alerts()
	if send == nil {
		return alerts, nil
	}
	var failed []error
	for _, alert := range alerts {
		if err := send(ctx, AlertMessage(alert)); err != nil {
			failed = append(failed, fmt.Errorf("send the %s budget notification: %w", alert.Status.Period, err))
		}
	}
	return alerts, errors.Join(failed...)
}

// RefusedKeys lists the usage.keys entries ax did not use because another
// provider's own key variable list claims the variable. Call it after Refresh.
func (s *Session) RefusedKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tracker.RefusedKeys()
}

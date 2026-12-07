package dash

import (
	"context"
	"time"

	"agenttricks/internal/usage/account"
)

// Only an explicit refresh can wake the provider worker early. The tracker
// enforces usage.poll for both scheduled and manually requested checks.
func (m *model) startProviderPolls(parent context.Context) func() {
	cfg := m.o.Session.Config()
	if cfg.Offline || !cfg.Accounts {
		return func() {}
	}
	interval := cfg.Poll
	if interval <= 0 {
		interval = account.DefaultPoll
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.guard(func() {
			timer := time.NewTicker(max(interval, minInterval))
			defer timer.Stop()
			for ctx.Err() == nil {
				if m.o.Session.RefreshAccounts(ctx) && ctx.Err() == nil {
					m.dataGen.Add(1)
					m.changed()
				}
				select {
				case <-ctx.Done():
					return
				case <-m.providerKick:
				case <-timer.C:
				}
			}
		})
	}()
	return func() {
		cancel()
		<-done
	}
}

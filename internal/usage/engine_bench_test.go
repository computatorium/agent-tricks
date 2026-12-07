package usage

import (
	"fmt"
	"testing"
	"time"
)

// syntheticEvents makes n requests spread over the last two days across a few
// models, sessions and accounts, like a busy machine's logs.
func syntheticEvents(n int, now time.Time) []Event {
	models := []string{"claude-opus-4-8", "claude-sonnet-4-6", "gpt-5.5", "gemini-2.5-pro", "claude-haiku-4-5-20251001"}
	events := make([]Event, n)
	for i := range events {
		events[i] = Event{
			Time: now.Add(-time.Duration(i) * 2 * time.Second), Harness: "claude", Surface: SurfaceCLI, Provider: "anthropic",
			Model: models[i%len(models)], Input: 1200, Output: 300, CacheRead: 40000, CacheWrite: 800,
			Session: fmt.Sprintf("s%d", i/200), Project: fmt.Sprintf("/p/%d", i%7), Root: "/work",
		}
	}
	return events
}

// BenchmarkSnapshotNewGeneration measures the first Snapshot after the logs
// changed, the cost the dashboard pays every second while a session writes.
func BenchmarkSnapshotNewGeneration(b *testing.B) {
	b.Setenv("AX_CACHE_DIR", b.TempDir())
	now := localNow()
	pricer, err := DefaultPricer(now, time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	source := &fakeEvents{generation: 1, events: syntheticEvents(90_000, now)}
	accounts := &fakeAccounts{version: 1}
	engine := NewEngine(EngineOptions{Events: source, Accounts: accounts, Pricer: pricer, Now: func() time.Time { return now },
		Budgets: BudgetConfig{Limits: map[BudgetPeriod]float64{BudgetDaily: 100, BudgetMonthly: 3000}, WarnPercent: 80, Basis: BudgetPaid}})
	b.ResetTimer()
	for b.Loop() {
		// A new generation with the same events plus the one just written.
		source.generation++
		source.events = append(source.events[:len(source.events):len(source.events)], Event{Time: now, Harness: "claude", Provider: "anthropic", Model: "gpt-5.5", Input: 1, Session: "live", Root: "/work"})
		engine.Snapshot(Filter{})
		source.events = source.events[:90_000]
	}
}

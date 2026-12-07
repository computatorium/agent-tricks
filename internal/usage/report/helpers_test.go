package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

var testNow = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

// printer returns a Printer over a buffer with the given capabilities.
func printer(caps ui.Caps) (*ui.Printer, *bytes.Buffer) {
	var out bytes.Buffer
	return ui.New(&out, caps), &out
}

var (
	plainCaps = ui.Caps{Width: 80}
	richCaps  = ui.Caps{Terminal: true, Color: false, Unicode: true, Width: 120}
)

// piSnapshot is one recorded request through pi: 1000 in, 500 out, $0.75.
func piSnapshot() usage.Snapshot {
	row := usage.Row{Input: 1000, Output: 500, Cost: 0.75, Requests: 1, Priced: usage.PricedRecorded, Provider: "anthropic", Last: testNow.Add(-time.Minute)}
	plain := row
	plain.Priced, plain.Provider = "", ""
	return usage.Snapshot{
		Now:    testNow,
		Filter: usage.Filter{Range: usage.Range7d},
		Stats: usage.Stats{
			Range:        usage.Range7d,
			Now:          testNow,
			Total:        plain,
			Models:       map[string]usage.Row{"claude-x": row},
			Providers:    map[string]usage.Row{"anthropic": plain},
			Harnesses:    map[usage.HarnessKey]usage.Row{{Harness: "pi", Surface: usage.SurfaceCLI}: plain},
			SessionCount: 1,
			Series:       []float64{0, 0.2, 0.75},
			SeriesLabel:  "per day",
		},
		Harnesses: []usage.HarnessStatus{{ID: "pi", Name: "pi", Installed: true, Files: 1, Requests: 1}},
	}
}

func output(t *testing.T, caps ui.Caps, draw func(p *ui.Printer)) string {
	t.Helper()
	p, out := printer(caps)
	draw(p)
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func mustContain(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
}

func mustNotContain(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(text, bad) {
			t.Errorf("output has %q:\n%s", bad, text)
		}
	}
}

// richSnapshot adds plans, spend, budgets and an opaque harness to piSnapshot.
func richSnapshot() usage.Snapshot {
	s := piSnapshot()
	s.Stats.Providers["openai"] = usage.Row{Input: 5000, Output: 1000, Cost: 0.25, Requests: 3}
	s.Stats.Total.Cost = 1.0
	s.Stats.Total.Requests = 4
	s.Stats.Models["gpt-x"] = usage.Row{Input: 5000, Output: 1000, Cost: 0.25, Requests: 3, Priced: usage.PricedApprox, Provider: "openai"}
	s.Stats.Previous = 0.5
	s.Stats.Rate, s.Stats.Burn, s.Stats.Active = 1200, 2.5, 1
	s.Spend = usage.Spend{Metered: 0.25, SubscriptionFees: 4.5, SubscriptionValue: 0.75}
	s.Budgets = []usage.BudgetStatus{{Period: usage.BudgetMonthly, Limit: 10, Spent: 8, Forecast: 12, Level: usage.BudgetWarn}}
	s.Forecast = usage.Forecast{MonthEnd: 12, DailyMean: 0.4}
	s.Harnesses = append(s.Harnesses, usage.HarnessStatus{ID: "antigravity", Name: "Antigravity", Installed: true, Opaque: true})
	s.Accounts = []usage.Account{{Key: "anthropic/max", Provider: "anthropic", Kind: usage.AccountSubscription, Label: "me@example.test", Harness: "claude", Plan: "max"}}
	s.Plans = []usage.Plan{{
		Provider: "anthropic", Account: "anthropic/max", Name: "Claude", Tier: "Max", Price: 100, HasPrice: true,
		State: usage.ReadingLive, Seen: testNow.Add(-2 * time.Minute),
		Windows: []usage.Window{{Label: usage.LabelFiveHour, Used: 0.42, Resets: testNow.Add(3*time.Hour + 5*time.Minute), Pace: 0.8, HasPace: true},
			{Label: usage.LabelWeekly, Used: 0.95, Resets: testNow.Add(2 * 24 * time.Hour), RunsOut: testNow.Add(40 * time.Minute)}},
		Credits: []usage.Credit{{Kind: usage.CreditUsage, Unit: "USD", Enabled: true, HasEnabled: true, Used: 3, HasUsed: true, Limit: 50, HasLimit: true}},
		Weeks:   []usage.WeekShare{{Used: 0.3, Known: true}, {}, {Used: 0.9, Known: true}},
		Hits:    map[string]int{usage.LabelFiveHour: 2},
		Spend:   300, WeeklyValue: 150, MeasuredWeeks: 3, APICredit: 100, HasPeak: true, Peak: 0.9,
		Options: []usage.TierOption{
			{Name: "Pro", Price: 20, Multiple: 0.2, Basis: "published", FiveHour: true},
			{Name: "Max", Price: 100, Current: true, Multiple: 1, FiveHour: true, APICredit: 100},
			{Name: "Ultra", Price: 200, Multiple: 2, Basis: "measured", Need: 1.2, HasNeed: true, WeeklyValue: 300, Verdict: "would help: 2 limit hits in 30d", Good: true, HasGood: true},
		},
		Notes: []string{"Max has five times the usage of Pro."},
	}}
	return s
}

package dash

import (
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/testenv"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// rowsSnapshot is two providers with usage, a third that only has an account,
// a plan, a model, a session and a project.
func rowsSnapshot() usage.Snapshot {
	anthropic := usage.Row{Input: 1000, Output: 500, Cost: 3, Requests: 4, Provider: "anthropic", Last: now.Add(-5 * time.Minute), MaxContext: 9000, ContextSum: 20000}
	openai := usage.Row{Input: 100, Output: 50, Cost: 1, Requests: 2, Provider: "openai", Last: now.Add(-9 * time.Minute)}
	total := usage.Row{Input: 1100, Output: 550, Cost: 4, Requests: 6}
	session := usage.SessionRow{ID: "/logs/p/sess-a.jsonl", Harness: "claude", Surface: usage.SurfaceCLI, Project: "/work/alpha", Model: "claude-x",
		Account: "anthropic/max-1", First: now.Add(-time.Hour), Row: anthropic}
	return usage.Snapshot{
		Now:    now,
		Filter: usage.Filter{Range: usage.Range7d},
		Stats: usage.Stats{
			Range: usage.Range7d, Now: now, Total: total,
			Models:    map[string]usage.Row{"claude-x": anthropic, "gpt-y": openai},
			Providers: map[string]usage.Row{"anthropic": anthropic, "openai": openai},
			Accounts:  map[string]usage.Row{"anthropic/max-1": anthropic},
			Projects:  map[string]usage.Row{"/work/alpha": anthropic},
			Sessions:  []usage.SessionRow{session},
		},
		Accounts: []usage.Account{
			{Key: "anthropic/max-1", Provider: "anthropic", Kind: usage.AccountSubscription, Label: "me@example.com", Plan: "max", Source: "~/.claude/.credentials.json",
				Reading: usage.Reading{State: usage.ReadingLive, Seen: now.Add(-time.Minute), Windows: []usage.Window{
					{Label: usage.LabelFiveHour, Minutes: 300, Used: 0.4, Resets: now.Add(2 * time.Hour)}},
					Credits: []usage.Credit{{Kind: usage.CreditPrepaid, Unit: "USD", HasBalance: true, Balance: 12, HasLimit: true, Limit: 20, Expires: now.Add(48 * time.Hour)}},
					Notes:   []string{"read from the Claude Code login's usage endpoint"}}},
			{Key: "google/key-1", Provider: "google", Kind: usage.AccountAPI, Label: "GEMINI_API_KEY", Source: "env GEMINI_API_KEY",
				Reading: usage.Reading{State: usage.ReadingUnavailable, Error: "the key was refused; check GEMINI_API_KEY"}},
		},
		Plans:  []usage.Plan{{Provider: "anthropic", Account: "anthropic/max-1", Name: "Claude", Tier: "Max", Price: 100, HasPrice: true, Windows: []usage.Window{{Label: usage.LabelWeekly, Used: 0.8}}}},
		Prices: usage.PriceStatus{Rows: 10, AsOf: "2026-11-01", Source: "built-in table"},
	}
}

func TestAProviderFilterLeavesOneProviderRow(t *testing.T) {
	s := rowsSnapshot()
	if got := len(providersGrid(s, true).rows); got != 3 {
		t.Fatalf("unfiltered providers = %d, want anthropic, openai and the account-only google", got)
	}
	s.Filter.Providers = []string{"anthropic"}
	s.Stats.Providers = map[string]usage.Row{"anthropic": s.Stats.Providers["anthropic"]}
	rows := providersGrid(s, true).rows
	if len(rows) != 1 || rows[0].drill.value != "anthropic" {
		t.Fatalf("a provider filter left %d rows, want only anthropic", len(rows))
	}
	s.Filter.Providers = []string{"google"}
	s.Stats.Providers = nil
	if rows := providersGrid(s, true).rows; len(rows) != 1 || rows[0].drill.value != "google" {
		t.Errorf("filtering to the account-only provider left %d rows", len(rows))
	}
}

func TestProvidersGridCountsAccountsAndDropsTheRules(t *testing.T) {
	g := providersGrid(rowsSnapshot(), true)
	for i, c := range g.columns {
		if c.Title == "billing rules" {
			t.Errorf("column %d is the billing rules", i)
		}
	}
	if g.columns[1].Title != "accounts" || g.flex != 0 {
		t.Errorf("columns = %v flex %d", g.columns, g.flex)
	}
	if got := g.rows[0].cells[1].Plain(); got != "1" {
		t.Errorf("anthropic accounts = %q", got)
	}
	for _, c := range accountsGrid(rowsSnapshot(), nil, true).columns {
		if c.Title == "source" {
			t.Error("the accounts table still has a source column")
		}
	}
}

func sampleOverview() activity.Overview {
	return activity.Overview{
		At: now, Loaded: true,
		Live: []activity.Live{
			{Harness: "claude", Session: "sess-a", Project: "/work/alpha", State: activity.LiveWorking, Since: now.Add(-3 * time.Minute), Seen: now},
			{Harness: "codex", Session: "zz", Project: "/work/agent-tricks", Model: "gpt-y", State: activity.LiveWaiting, Since: now.Add(-4 * time.Minute), Seen: now},
		},
		Runs: []activity.Run{
			{ID: "r1", Task: "fix the build", Host: "claude", State: activity.RunInterrupted, Updated: now.Add(-time.Hour), Steps: activity.Steps{Total: 4, Done: 1}, Next: "ax resume r1"},
			{ID: "r2", Task: "write docs", Host: "codex", State: activity.RunStopped, Updated: now.Add(-2 * time.Hour), Steps: activity.Steps{Total: 2, Failed: 1}, Next: "ax resume r2"},
		},
		Briefs: []activity.Brief{{Project: "/work/alpha", ID: "b1", Question: "how do caches bill?"}},
	}
}

func sampleTips() []tips.Tip {
	return []tips.Tip{
		{ID: tips.LimitSoon, Level: tips.LevelWarn, Text: "the weekly limit runs out in 6h", Do: "ax usage plans", Screen: "plans"},
		{ID: tips.HooksOff, Level: tips.LevelAct, Text: "hooks are off, so sessions do not report", Do: "ax hook on"},
	}
}

// proseOf is every span of a line on its own: columns are padded inside a
// span, so a gap within one span is a gap in prose.
func proseOf(lines []line) []string {
	var out []string
	for _, l := range lines {
		for _, span := range l {
			out = append(out, span.Text)
		}
	}
	return out
}

func TestDashScreensHaveNoProseGaps(t *testing.T) {
	s := rowsSnapshot()
	w := sampleOverview()
	for _, unicode := range []bool{true, false} {
		theme := tui.DefaultTheme()
		theme.Unicode = unicode
		for name, g := range map[string]grid{"providers": providersGrid(s, unicode), "accounts": accountsGrid(s, nil, unicode), "models": modelsGrid(s, unicode),
			"sessions": sessionsGrid(s, unicode), "projects": projectsGrid(s, unicode)} {
			for _, row := range g.rows {
				for _, cell := range row.cells {
					testenv.CheckProse(t, name, cell.Plain())
				}
			}
		}
		for _, row := range report.WorkRows(s, w, now) {
			for _, cell := range report.SessionTable([]report.WorkRow{row}, now, unicode).Rows[0] {
				testenv.CheckProse(t, "work rows", cell.Plain())
			}
		}
		testenv.CheckProse(t, "workLines", proseOf(workOf(theme, s, w, 100))...)
		testenv.CheckProse(t, "workSummary", proseOf(workSummary(theme, s, w, 100, 3))...)
		testenv.CheckProse(t, "tipLines", proseOf(tipLines(theme, sampleTips(), 100, 0))...)
		for _, d := range everyDrill() {
			testenv.CheckProse(t, "detail "+string(d.dimension), proseOf(detailLines(theme, s, sampleOverview(), nil, d, 60))...)
		}
	}
}

func everyDrill() []drill {
	return []drill{{usage.DimProvider, "anthropic"}, {usage.DimProvider, "google"}, {usage.DimAccount, "anthropic/max-1"}, {usage.DimModel, "claude-x"},
		{usage.DimSession, "/logs/p/sess-a.jsonl"}, {usage.DimProject, "/work/alpha"}}
}

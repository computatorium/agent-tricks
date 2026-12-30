package planning

import (
	"strings"
	"testing"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/usage"
)

func TestPlanProviderFromDelegates(t *testing.T) {
	p := core.Plan{Nodes: []core.Assignment{
		{Model: catalog.Selection{Provider: "openai"}},
		{Node: core.Node{Conditional: true}, Model: catalog.Selection{Provider: "other"}},
	}}
	if got := planProvider(p); got != "openai" {
		t.Fatalf("expected the required delegate's provider, got %q", got)
	}
	p.Root.Model.Provider = "other"
	if got := planProvider(p); got != "" {
		t.Fatalf("mixed-provider plan resolved to %q", got)
	}
}

func TestTightestWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	plans := []usage.Plan{
		{Provider: "other", Windows: []usage.Window{{Label: "5h", Used: 0.99}}},
		{Provider: "expired", WeeklyValue: 0.01, Windows: []usage.Window{{Label: usage.LabelWeekly, Used: 1, Resets: now}}},
		{Provider: "gifted", WeeklyValue: 0.01, Windows: []usage.Window{{Label: usage.LabelWeekly, GiftedReset: &now}}},
		{Provider: "anthropic", WeeklyValue: 40, Windows: []usage.Window{
			{Label: usage.LabelFiveHour, Used: 0.3, Resets: now.Add(time.Hour)},
			{Label: usage.LabelWeekly, Used: 0.6, Resets: now.Add(48 * time.Hour)},
			{Label: "old", Used: 0.95, Resets: now.Add(-time.Hour)},
		}},
	}
	for _, tc := range []struct {
		name     string
		provider string
		want     *core.LimitWindow
	}{
		{"weekly is tightest and carries capacity", "anthropic", &core.LimitWindow{Label: usage.LabelWeekly, Used: 0.6, Resets: now.Add(48 * time.Hour), CapacityUSD: 40}},
		{"no data for the provider", "openai", nil},
		{"expired capacity cannot block a new plan", "expired", nil},
		{"waiting for a reading after a gifted reset", "gifted", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tightestWindow(plans, tc.provider, now, time.Hour)
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestReadinessOnPlainDirectory(t *testing.T) {
	p := core.Plan{MaxParallel: 4, Waves: 1, Root: core.Assignment{Node: core.Node{ID: "root", Role: "orchestrator"}},
		Nodes: []core.Assignment{{Node: core.Node{ID: "builder-1", Role: "builder", Owner: "root", Wave: 1}}}}
	if err := Assess(t.Context(), t.TempDir(), "claude", &p, nil, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	warnings, est := p.Warnings, p.Estimates
	if est == nil || !est.Estimated {
		t.Fatalf("want a marked estimate, got %+v", est)
	}
	var notGit bool
	for _, w := range warnings {
		notGit = notGit || w.Code == core.WarnNotGit && w.Fix != ""
	}
	if !notGit {
		t.Fatalf("a temporary directory is not a repository: %+v", warnings)
	}
}

func TestLearnedExhaustionDuringPlan(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	end := now.Add(time.Hour)
	for _, tc := range []struct {
		name       string
		limit      string
		confidence usage.ForecastConfidence
		when       time.Time
		ambiguous  bool
		want       bool
	}{
		{"account window", usage.LabelFiveHour, usage.ForecastMedium, now.Add(time.Minute), false, true},
		{"low confidence", usage.LabelFiveHour, usage.ForecastLow, now.Add(time.Minute), false, false},
		{"outside run", usage.LabelFiveHour, usage.ForecastHigh, now.Add(45 * time.Minute), false, false},
		{"late estimate", usage.LabelWeekly, usage.ForecastHigh, now.Add(-time.Minute), false, false},
		{"model specific", "other model", usage.ForecastHigh, now.Add(time.Minute), false, false},
		{"unknown login", usage.LabelFiveHour, usage.ForecastHigh, now.Add(time.Minute), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plans := []usage.Plan{{Provider: "openai", Windows: []usage.Window{
				{Label: usage.LabelWeekly, Used: 0.8, Resets: end},
				{Label: tc.limit, Used: 0.2, Resets: end, Exhaustion: &usage.ExhaustionForecast{ExhaustsAt: &tc.when, Confidence: tc.confidence}},
			}}}
			if tc.ambiguous {
				plans = append(plans, usage.Plan{Provider: "openai", Windows: []usage.Window{{Label: usage.LabelWeekly, Used: 0.99, Resets: end}}})
			}
			duration := 30 * time.Minute
			limit := tightestWindow(plans, "openai", now, duration)
			facts := core.Facts{Now: now, Git: true, Limit: limit}
			warnings := core.Preflight(core.Plan{MaxParallel: 1}, facts, core.Estimates{Seconds: int(duration.Seconds())})
			if tc.want {
				if len(warnings) != 1 || warnings[0].Code != core.WarnUsageLimit || !strings.Contains(warnings[0].Message, "observed rate") || !strings.Contains(warnings[0].Fix, "ax usage plans") {
					t.Fatalf("unexpected warnings: %+v", warnings)
				}
			} else if len(warnings) != 0 {
				t.Fatalf("unsubstantiated warning: %+v", warnings)
			}
		})
	}
}

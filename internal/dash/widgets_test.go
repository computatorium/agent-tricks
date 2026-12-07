package dash

import (
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/login"
	"agenttricks/internal/usage"
)

func TestAdaptiveWidgetLayout(t *testing.T) {
	snap := usage.Snapshot{}
	empty := Widgets(snap, activity.Overview{}, nil)
	if len(empty) != 1 || empty[0].Spec.ID != layout.Usage || !strings.Contains(empty[0].Data.Empty, "ax usage setup") {
		t.Fatalf("empty overview = %+v", empty)
	}

	snap.Harnesses = []usage.HarnessStatus{{ID: "codex", Name: "Codex", Installed: true}, {ID: "pi", Name: "Pi"}}
	snap.Budgets = []usage.BudgetStatus{{Period: usage.BudgetMonthly, Limit: 50, Spent: 25}}
	logins := []login.HarnessStatus{{Harness: "codex", Accounts: []login.Listed{{Account: login.Account{ID: "work", Nickname: "work"}}}}}
	adaptive := ResolveLayout("", snap, activity.Overview{}, logins)
	widgets := WidgetsWithLogins(snap, activity.Overview{}, logins, adaptive)
	var ids []WidgetID
	for _, widget := range widgets {
		ids = append(ids, widget.Spec.ID)
		if widget.Spec.ID == layout.Accounts && (len(widget.Data.Rows) != 1 || widget.Data.Rows[0].Label != "work") {
			t.Fatalf("managed account missing: %+v", widget.Data)
		}
	}
	if !slices.Equal(ids, []WidgetID{layout.Inventory, layout.Accounts, layout.Budgets}) {
		t.Fatalf("configured widgets = %v", ids)
	}

	pinned, err := adaptive.Set(layout.Inventory, WidgetWide, true)
	if err != nil {
		t.Fatal(err)
	}
	if actual := ResolveLayout(pinned.String(), usage.Snapshot{}, activity.Overview{}, nil); !slices.Equal(pinned, actual) {
		t.Fatalf("saved layout changed with input: got %v, want %v", actual, pinned)
	}
}

func TestWidgetDataUsesSnapshotAndSanitizesLabels(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	snap := usage.Snapshot{
		Now:   now,
		Spend: usage.Spend{Metered: 8, MeteredCovered: 3, Reported: 2, SubscriptionFees: 1, SubscriptionValue: 10},
		Stats: usage.Stats{Total: usage.Row{Requests: 1, Cost: 18}, Series: []float64{18}, Previous: 12,
			Models: map[string]usage.Row{"alpha": {Cost: 1}, "zen\x1b": {Cost: 2}}},
		Plans: []usage.Plan{
			{Provider: "anthropic", Account: "anthropic-1", Windows: []usage.Window{{Label: "weekly", Used: 0.7}}},
			{Provider: "openai", Account: "openai-1", Windows: []usage.Window{{Label: "5h", Used: 0.3}}},
		},
	}
	snap.Filter.Providers = []string{"openai"}
	result := Widgets(snap, activity.Overview{}, nil)
	indexed := map[WidgetID]WidgetData{}
	for _, widget := range result {
		indexed[widget.Spec.ID] = widget.Data
	}
	if data := indexed[layout.Spend]; len(data.Metrics) != 3 || data.Metrics[0].Value != 8 || data.Metrics[1].Value != 10 {
		t.Errorf("wrong spend breakdown: %+v", data)
	}
	if data := indexed[layout.Trend]; len(data.Metrics) != 1 || data.Metrics[0].Value != 50 || !slices.Equal(data.Series, []float64{18}) {
		t.Errorf("wrong spend trend: %+v", data)
	}
	if data := indexed[layout.Models]; len(data.Rows) != 2 || data.Rows[0].Label != "zen" {
		t.Errorf("model ordering or escaping failed: %+v", data)
	}
	if data := indexed[layout.Limits]; len(data.Rows) != 1 || data.Rows[0].Label != "5h" || data.Rows[0].Value != 30 {
		t.Errorf("provider filter not applied to limits: %+v", data)
	}
}

func TestActivityWidgetCountsWorkingWaitingAndUnfinished(t *testing.T) {
	work := activity.Overview{
		Loaded: true,
		Live:   []activity.Live{{State: activity.LiveWaiting, Harness: "codex"}, {State: activity.LiveWorking, Harness: "claude"}, {State: activity.LiveIdle}},
		Runs:   []activity.Run{{State: activity.RunRunning}, {State: activity.RunCompleted}, {State: activity.RunStopped, Old: true}},
	}
	result := Widgets(usage.Snapshot{}, work, nil)
	if len(result) != 1 || result[0].Spec.ID != layout.Activity {
		t.Fatalf("expected only the active widget: %+v", result)
	}
	data := result[0].Data
	if len(data.Rows) != 3 || len(data.Metrics) != 3 {
		t.Fatalf("wrong counted activity: %+v", data)
	}
	for _, metric := range data.Metrics {
		if metric.Value != 1 {
			t.Errorf("unexpected metric: %+v", metric)
		}
	}
}

func TestSpendOnlyLayoutDisclosesPricingCoverage(t *testing.T) {
	placements := DefaultLayout()
	for i := range placements {
		placements[i].Hidden = placements[i].ID != layout.Spend
	}
	for _, test := range []struct {
		name     string
		cost     float64
		unpriced int64
		billed   float64
		metrics  int
		last     string
	}{
		{"all priced", 8, 0, 0, 3, "Usage at API prices"},
		{"partly priced", 8, 20, 0, 3, "Priced usage value"},
		{"no prices", 0, 100, 0, 0, ""},
		{"reported billing only", 0, 100, 4, 1, "Estimated paid"},
	} {
		t.Run(test.name, func(t *testing.T) {
			snap := usage.Snapshot{
				Spend: usage.Spend{Reported: test.billed, HasReported: test.billed > 0},
				Stats: usage.Stats{Total: usage.Row{Input: 100, Cost: test.cost, Requests: 2}, UnpricedTokens: test.unpriced},
			}
			explicit := ResolveLayout(placements.String(), snap, activity.Overview{}, nil)
			widgets := Widgets(snap, activity.Overview{}, explicit)
			if len(widgets) != 1 || widgets[0].Spec.ID != layout.Spend {
				t.Fatalf("wrong spend-only widget layout: %+v", widgets)
			}
			data := widgets[0].Data
			if strings.Contains(data.Empty, "tokens have no price") != (test.unpriced > 0) {
				t.Errorf("unpriced coverage for %d tokens = %q", test.unpriced, data.Empty)
			}
			if len(data.Metrics) != test.metrics {
				t.Fatalf("wrong metric count: %+v", data.Metrics)
			}
			if test.metrics > 0 && data.Metrics[test.metrics-1].Label != test.last {
				t.Fatalf("wrong final metric label: %+v", data.Metrics)
			}
		})
	}
}

func TestActivityWidgetAndAgentsAgreeAfterSessionResumes(t *testing.T) {
	s := rowsSnapshot()
	w := activity.Overview{Loaded: true, Live: []activity.Live{{Harness: "claude", Session: "sess-a", State: activity.LiveWaiting, Since: now.Add(-10 * time.Minute)}}}
	widget := activityWidget(s, w)
	rows := agentRowsOf(s, w).sessions
	if len(rows) != 1 || rows[0].State != activity.LiveWorking || len(widget.Rows) != 1 || !strings.Contains(widget.Rows[0].Detail, "working") {
		t.Fatalf("agents %+v, widget %+v", rows, widget)
	}
	if widget.Metrics[0].Label != "Working" || widget.Metrics[0].Value != 1 || widget.Metrics[1].Value != 0 {
		t.Fatal(widget.Metrics)
	}
}

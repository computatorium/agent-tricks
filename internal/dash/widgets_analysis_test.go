package dash

import (
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func TestAnalysisWidgetsUseExistingUsageDimensions(t *testing.T) {
	total := usage.Row{Requests: 4, Input: 10, Output: 40, CacheRead: 20, CacheWrite: 10, Reasoning: 16,
		SubagentRequests: 2, SubagentCost: 0.25, MaxContext: 120, ContextSum: 320, Cost: 2, UnpricedRequests: 1, Priced: usage.PricedRecorded}
	s := usage.Snapshot{Stats: usage.Stats{Total: total, UnpricedTokens: 20, Models: map[string]usage.Row{"example": total},
		Harnesses: map[usage.HarnessKey]usage.Row{{Harness: "pi", Surface: "cli"}: total},
		Sessions:  []usage.SessionRow{{Row: total, Project: "/work/example", Harness: "pi", Model: "example"}}, SessionCount: 1},
		Spend: usage.Spend{Metered: 5, MeteredCovered: 3, HasReported: true, Reported: 2, SubscriptionFees: 1}}
	s.Stats.Minutes[59] = 300
	for _, tc := range []struct {
		id    WidgetID
		value float64
	}{
		{layout.Cache, 50}, {layout.Context, 120}, {layout.Reasoning, 16}, {layout.Delegation, 2}, {layout.Coverage, 75},
		{layout.Velocity, 60}, {layout.Intensity, 1}, {layout.Billing, 5},
	} {
		data := widgetData(tc.id, s, activity.Overview{}, nil)
		if len(data.Metrics) == 0 || data.Metrics[0].Value != tc.value {
			t.Errorf("%s: metrics %+v", tc.id, data.Metrics)
		}
	}
	cost := modelAnalysisWidget(layout.UnitCost, s.Stats)
	if len(cost.Rows) != 1 || cost.Rows[0].Value != 2.0/3.0 || !strings.Contains(cost.Rows[0].Detail, "3 of 4") {
		t.Fatalf("partially priced requests: %+v", cost)
	}
	surfaces := surfacesWidget(s)
	if len(surfaces.Rows) != 1 || surfaces.Rows[0].Value != 4 || !strings.Contains(surfaces.Rows[0].Label, "cli") {
		t.Errorf("surfaces %+v", surfaces)
	}
	f := outlookWidget(usage.Snapshot{Forecast: usage.Forecast{HasHistory: true, Basis: usage.BudgetValue}})
	if len(f.Metrics) != 3 || !strings.Contains(f.Empty, "All accounts") {
		t.Errorf("known zero forecast %+v", f)
	}
}

func TestTimelineIncludesPendingAndHistoricalGifts(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	old, reset, out := now.Add(-time.Hour), now.Add(3*time.Hour), now.Add(time.Hour)
	s := usage.Snapshot{Now: now, Plans: []usage.Plan{{Provider: "openai", Account: "openai/work", Windows: []usage.Window{
		{Label: "weekly", GiftedReset: &old}, {Label: "five-hour", Used: 0.8, Resets: reset, LastGiftedReset: &old, Exhaustion: &usage.ExhaustionForecast{ProjectedUsed: 1.3, ExhaustsAt: &out, Confidence: usage.ForecastMedium, Samples: 4, ObservedAt: now}},
	}}}}
	for _, id := range []WidgetID{layout.Runway, layout.Resets} {
		data := windowTimelineWidget(id, s)
		if len(data.Rows) != 2 || !strings.Contains(data.Rows[0].Detail, "awaiting post-reset reading") || data.Rows[0].Unit != "" || !strings.Contains(data.Rows[1].Detail, "last gifted reset") {
			t.Fatalf("%s: %+v", id, data)
		}
	}
	if row := windowTimelineWidget(layout.Runway, s).Rows[1]; row.Value != 130 || !strings.Contains(row.Detail, "2h before scheduled reset") || !strings.Contains(row.Detail, "4 intervals") {
		t.Errorf("exhaustion row %+v", row)
	}
}

func TestDashboardTrendUsesOnlyElapsedBuckets(t *testing.T) {
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	s := usage.Stats{Total: usage.Row{Requests: 2}, Series: make([]float64, 48), SeriesStart: start, SeriesWidth: 30 * time.Minute, Now: start.Add(45 * time.Minute)}
	s.Series[1] = 1
	d := trendWidget(s)
	if !slices.Equal(d.Series, []float64{0, 1}) || d.SeriesEnd != "00:45" || d.SeriesStart != "00:00" {
		t.Fatalf("chart %+v", d)
	}
}

func TestBalancesKeepCurrencyAndScope(t *testing.T) {
	s := usage.Snapshot{Filter: usage.Filter{Providers: []string{"openai"}}, Accounts: []usage.Account{
		{Key: "openai/key", Provider: "openai", Reading: usage.Reading{Credits: []usage.Credit{{Kind: "grant", HasBalance: true, Balance: 0, Unit: "USD"}, {Kind: "grant", HasBalance: true, Balance: 40, Unit: "credits"}}}},
		{Key: "anthropic/key", Provider: "anthropic", Reading: usage.Reading{Credits: []usage.Credit{{HasBalance: true, Balance: 9, Unit: "USD"}}}},
	}}
	data := creditsWidget(s)
	if len(data.Rows) != 2 || data.Rows[0].Unit != "USD" || data.Rows[0].Value != 0 || data.Rows[1].Unit != "credits" {
		t.Fatalf("balances %+v", data)
	}
}

func TestShapesAdaptRankDepthAndDetail(t *testing.T) {
	w := Widget{Data: WidgetData{Rows: make([]WidgetRow, 10), Metrics: make([]WidgetMetric, 4)}}
	for i := range w.Data.Rows {
		w.Data.Rows[i].Detail = "Account, estimate and observation time"
	}
	for _, tc := range []struct {
		size          WidgetSize
		metrics, rows int
	}{{WidgetCompact, 4, 2}, {WidgetStandard, 4, 4}, {WidgetWide, 4, 6}, {WidgetTall, 4, 10}, {WidgetLarge, 4, 10}} {
		w.Placement.Size = tc.size
		metrics, rows := visibleWidgetData(w)
		if len(metrics) != tc.metrics || len(rows) != tc.rows {
			t.Errorf("%s %d metrics, %d rows", tc.size, len(metrics), len(rows))
		}
	}
	if len(widgetDetailLines(WidgetTall, w.Data.Rows[0].Detail, 20)) < 2 {
		t.Fatal("tall details should wrap")
	}
}

func TestRunwayShowsAlreadyExhaustedWindow(t *testing.T) {
	now := time.Now()
	s := usage.Snapshot{Now: now, Plans: []usage.Plan{{Account: "sub", Windows: []usage.Window{{Label: "Weekly", Used: 1, Resets: now.Add(time.Hour)}}}}}
	data := windowTimelineWidget(layout.Runway, s)
	if len(data.Rows) != 1 || !strings.Contains(data.Rows[0].Label, "limit reached") {
		t.Fatalf("exhausted: %+v", data)
	}
}

func TestWidgetQuotaFieldsAndExactDrillKeys(t *testing.T) {
	at := now.Add(time.Hour)
	s := usage.Snapshot{Now: now, Stats: usage.Stats{Projects: map[string]usage.Row{
		"/first/project": {Cost: 2}, "/another/project": {Cost: 1},
	}}, Plans: []usage.Plan{{Account: "work", State: usage.ReadingStale, Windows: []usage.Window{
		{Label: "Weekly", Used: .75, Resets: at, ObservedAt: now, Exhaustion: &usage.ExhaustionForecast{ProjectedUsed: 1.2, ExhaustsAt: &at, Confidence: usage.ForecastLow, Samples: 3, ObservedAt: now}},
	}}}}
	rows := widgetData(layout.Projects, s, activity.Overview{}, nil).Rows
	if len(rows) != 2 || rows[0].Label != rows[1].Label || rows[0].Target == nil || rows[1].Target == nil ||
		rows[0].Target.Value != "/first/project" || rows[1].Target.Value != "/another/project" {
		t.Fatalf("ambiguous drill targets: %+v", rows)
	}
	for _, id := range []WidgetID{layout.Runway, layout.Resets, layout.Limits} {
		rows := widgetData(id, s, activity.Overview{}, nil).Rows
		if len(rows) != 1 || rows[0].Quota == nil {
			t.Fatalf("%s: missing typed quota", id)
		}
		q := rows[0].Quota
		if q.Window != "Weekly" || q.Used != .75 || q.Forecast.ProjectedUsed != 1.2 || q.Forecast.Samples != 3 || q.Reading != usage.ReadingStale || !q.Reset.Equal(at) {
			t.Fatalf("%s: %+v", id, q)
		}
	}
}

func TestTrendAndRankingsDisclosePartialCosts(t *testing.T) {
	row := usage.Row{Requests: 2, UnpricedRequests: 1, Input: 10, Priced: usage.PricedExact, Cost: 1}
	stats := usage.Stats{Total: row, Series: []float64{1}, Previous: 2, Providers: map[string]usage.Row{"custom": row}}
	if d := trendWidget(stats); len(d.Metrics) != 0 || len(d.Series) != 1 || d.Empty == "" {
		t.Fatalf("partial trend = %+v", d)
	}
	if d := rankingWidget(usage.Snapshot{Stats: stats}, report.ByProvider, ""); len(d.Rows) != 1 || !strings.Contains(d.Rows[0].Detail, "1 unpriced request") {
		t.Fatalf("partial provider = %+v", d)
	}
	stats.Total.UnpricedRequests = 2
	if d := trendWidget(stats); len(d.Series) != 0 || d.Empty == "" {
		t.Fatalf("unpriced trend = %+v", d)
	}
	stats.Total.UnpricedRequests = 0
	stats.PreviousPartial = true
	if _, ok := stats.Change(); ok {
		t.Fatal("compared costs against an incomplete period")
	}
}

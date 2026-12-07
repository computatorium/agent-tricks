package dash

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

func TestWebAverageCostKeepsPriceBasis(t *testing.T) {
	for _, tc := range []struct {
		name   string
		priced usage.Priced
		cost   float64
		want   string
	}{
		{"missing", usage.PricedNone, 0, "—"},
		{"approximate", usage.PricedApprox, 3, "≈$1.50"},
		{"exact", usage.PricedExact, 3, "$1.50"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := usage.Row{Requests: 2, Priced: tc.priced, Cost: tc.cost, Input: 100}
			s := usage.Snapshot{Stats: usage.Stats{Models: map[string]usage.Row{"example": row}}}
			g := modelsGrid(s, true)
			if got := g.rows[0].cells[5].Plain(); got != tc.want {
				t.Errorf("grid average = %q, want %q", got, tc.want)
			}
			group := webUsage(s.Now, row)
			if !slices.Contains(group.Facts, webFact{Label: "Cost per request", Value: tc.want}) {
				t.Errorf("web detail average is missing or incorrect: %+v", group.Facts)
			}
			p := &pane{theme: tui.DefaultTheme(), width: 80, snap: s}
			p.rowFields(row)
			found := false
			for _, line := range p.out {
				var text strings.Builder
				for _, part := range line {
					text.WriteString(part.Text)
				}
				if strings.Contains(text.String(), "per request") && strings.HasSuffix(text.String(), tc.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("terminal detail average missing %q", tc.want)
			}
		})
	}
}

func TestWebAgentsUseDrillableRowsAndKeepFullTask(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	s := usage.Snapshot{Now: now}
	task := strings.Repeat("Continue work ", 8)
	work := activity.Overview{
		Loaded: true,
		Live:   []activity.Live{{Harness: "codex", Session: "t1", State: activity.LiveWaiting, Since: now.Add(-time.Minute)}},
		Runs:   []activity.Run{{ID: "r1", State: activity.RunInterrupted, Task: task, Next: "ax resume r1", Updated: now, Steps: activity.Steps{Done: 1, Total: 2}}},
	}
	groups := webAgents(s, work)
	session := groups[1].Table.Rows[0]
	if session.Dimension != dimWork || session.Value != "codex\x00t1" || session.Cells[0] != "t1" || session.Cells[1] != "waiting" {
		t.Fatalf("unexpected session row: %+v", session)
	}
	run := groups[2].Table.Rows[0]
	if run.Dimension != dimRun || run.Value != "r1" || run.Cells[0] != task || run.Cells[4] != "1 of 2" {
		t.Fatalf("unexpected run row: %+v", run)
	}
	detail := webDetailGroups(s, work, nil, drill{run.Dimension, run.Value})
	if detail[0].Command != work.Runs[0].Next || detail[0].Description != task {
		t.Fatalf("unexpected run detail: %+v", detail)
	}
}

func TestWebAgentsEmptySessionsOnlySuggestsMissingHooks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hooks []string
		want  string
	}{
		{name: "missing", want: "ax hook on"},
		{name: "configured", hooks: []string{"codex"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			groups := webAgents(usage.Snapshot{}, activity.Overview{Loaded: true, Hooks: tc.hooks})
			sessions := groups[1]
			if sessions.Table != nil || sessions.Empty == "" || len(sessions.Notes) != 0 || sessions.Command != tc.want {
				t.Fatalf("unexpected empty sessions group: %+v", sessions)
			}
		})
	}
}

func TestWebPlanWindowsAndSourcesAreStructured(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	s := usage.Snapshot{
		Now: now,
		Plans: []usage.Plan{{Provider: "openai", Name: "ChatGPT", Tier: "Plus",
			Windows: []usage.Window{{Label: "Five-hour", Minutes: 300, Used: .4, Resets: reset,
				Exhaustion: &usage.ExhaustionForecast{ProjectedUsed: .6, Confidence: usage.ForecastMedium, Samples: 4}}},
			Credits: []usage.Credit{{Kind: usage.CreditPrepaid, Unit: "USD", HasBalance: true, Balance: 10, Expires: reset}},
			Weeks:   []usage.WeekShare{{Known: false}, {Used: .5, Known: true}},
		}},
	}
	plans := webPlans(s, true)
	window := plans[0].Windows[0]
	if window.Used == nil || *window.Used != .4 || !window.ResetAt.Equal(reset) || window.Facts[0].Value != "60% at reset" {
		t.Fatalf("unexpected window: %+v", window)
	}
	if plans[0].Credits[0].Expiry != "Expires in 1h" || plans[0].Groups[0].Table.Rows[0].Cells[1] != "Unknown" {
		t.Fatalf("unexpected plan credits or weeks: %+v", plans[0])
	}
	if len(plans) != 2 || plans[1].Title != "Sources" || len(plans[1].Groups) == 0 {
		t.Fatalf("missing provider sources: %+v", plans)
	}
	body, err := json.Marshal(webView{Groups: plans, Detail: &webDetail{Groups: plans}})
	if err != nil || strings.Contains(string(body), `"lines":`) || strings.Contains(string(body), `"links":`) {
		t.Fatalf("unexpected wire payload: %s (%v)", body, err)
	}
}

func TestWebGiftedResetOmitsUsageUntilNextReading(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	window := usage.Window{Label: "Five-hour", Resets: now.Add(time.Hour), GiftedReset: &now}
	body, err := json.Marshal(webLimit(now, window))
	if err != nil || strings.Contains(string(body), `"used":`) || strings.Contains(string(body), `"reset_at":`) ||
		!strings.Contains(string(body), "awaiting a new quota reading") {
		t.Fatalf("unexpected pending reset: %s (%v)", body, err)
	}
	window.GiftedReset = nil
	body, err = json.Marshal(webLimit(now, window))
	if err != nil || !strings.Contains(string(body), `"used":0`) {
		t.Fatalf("observed zero must still be shown: %s (%v)", body, err)
	}
}

func TestWebCitationsLinkOnlyToHTTPSchemes(t *testing.T) {
	g := webGroup{}
	g.cite(usage.Citation{URL: "https://example.com/policy", Checked: "2026-12-07"})
	g.cite(usage.Citation{URL: "local files"})
	g.cite(usage.Citation{URL: "javascript:alert(1)"})
	if g.Notes[0].Href == "" || g.Notes[1].Href != "" || g.Notes[2].Href != "" {
		t.Fatalf("unexpected citation links: %+v", g.Notes)
	}
}

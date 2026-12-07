package dash

import (
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func TestWebTableKeysKeepRawValuesAndOmitUnknowns(t *testing.T) {
	rows := agentRows{sessions: []report.WorkRow{
		{Session: "one", Since: now.Add(-2 * time.Hour), Requests: 2, Cost: .009, Priced: usage.PricedRecorded},
		{Session: "two", Requests: 1, Priced: usage.PricedNone},
	}, runs: []activity.Run{{ID: "run", Updated: now, Steps: activity.Steps{Done: 2, Total: 10}}}}
	sessions := webWorkTable(usage.Snapshot{Now: now}, rows)
	if sessions.Rows[0].Numbers[5] != .009 || sessions.Rows[0].Numbers[6] != 7200 || len(sessions.Rows[1].Numbers) != 0 {
		t.Fatalf("session keys: %+v", sessions.Rows)
	}
	run := webRunTable(now, rows).Rows[0]
	if run.Numbers[4] != .2 || run.Numbers[5] != float64(now.UnixMilli()) {
		t.Fatalf("run keys: %+v", run)
	}
	p := usage.Plan{Weeks: []usage.WeekShare{{}, {Known: true, Used: .004}}, Options: []usage.TierOption{{Current: true, Price: 20}, {Multiple: 3, Price: 70}}}
	weeks := webPlanWeeks(p).Table.Rows
	if _, known := weeks[0].Numbers[1]; known || weeks[1].Numbers[0] != 1 || weeks[1].Numbers[1] != .004 {
		t.Fatalf("week keys: %+v", weeks)
	}
	options := webTierComparison(p).Table.Rows
	if options[0].Numbers[2] != 1 || options[1].Numbers[1] != 70 || options[1].Numbers[2] != 3 {
		t.Fatalf("tier keys: %+v", options)
	}
}

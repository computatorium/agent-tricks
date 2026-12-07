package report

import (
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/testenv"
	"agenttricks/internal/usage"
)

func workSnapshot() usage.Snapshot {
	s := piSnapshot()
	s.Stats.Sessions = []usage.SessionRow{
		{ID: "/logs/p/sess-a.jsonl", Harness: "claude", Project: "/work/alpha", Model: "claude-x", Row: usage.Row{Cost: 1.5, Requests: 3, Last: testNow.Add(-10 * time.Minute)}},
		{ID: "sess-old", Harness: "claude", Project: "/work/old", Model: "claude-x", Row: usage.Row{Cost: 9, Requests: 1, Last: testNow.Add(-3 * time.Hour)}},
		{ID: "sess-b", Harness: "codex", Project: "/work/beta", Model: "gpt-y", Row: usage.Row{Cost: 0.25, Requests: 1, Last: testNow.Add(-2 * time.Minute)}},
	}
	return s
}

func TestWorkRowsHourBoundary(t *testing.T) {
	for _, age := range []time.Duration{time.Hour - time.Nanosecond, time.Hour, time.Hour + time.Nanosecond} {
		s := usage.Snapshot{Stats: usage.Stats{Sessions: []usage.SessionRow{{Row: usage.Row{Last: testNow.Add(-age)}}}}}
		if got := len(WorkRows(s, activity.Overview{}, testNow)) > 0; got != (age < time.Hour) {
			t.Errorf("age %v included = %v", age, got)
		}
	}
}

func TestWorkRowsMergePresenceAndUsage(t *testing.T) {
	w := activity.Overview{Live: []activity.Live{
		{Harness: "claude", Session: "sess-a", State: activity.LiveWorking, Since: testNow.Add(-5 * time.Minute), Seen: testNow},
		{Harness: "pi", Session: "only-hooks", Project: "/work/gamma", Model: "m", State: activity.LiveIdle, Seen: testNow.Add(-time.Minute)},
		{Harness: "codex", Session: "other-harness-id", State: activity.LiveWorking},
	}}
	rows := WorkRows(workSnapshot(), w, testNow)
	byID := map[string]WorkRow{}
	for _, r := range rows {
		byID[r.Session] = r
	}
	if _, old := byID["sess-old"]; old {
		t.Error("a session idle for three hours is not active")
	}
	merged := byID["sess-a"]
	if merged.State != activity.LiveWorking || merged.Cost != 1.5 || merged.Project != "/work/alpha" {
		t.Errorf("merged = %+v, want usage cost and hook state together", merged)
	}
	if only := byID["only-hooks"]; only.State != activity.LiveIdle || only.Project != "/work/gamma" || only.Requests != 0 {
		t.Errorf("presence only = %+v", only)
	}
	if b := byID["sess-b"]; b.State != "" || b.Cost != 0.25 {
		t.Errorf("a logged session with no hook = %+v", b)
	}
	if _, matched := byID["other-harness-id"]; !matched || len(rows) != 4 {
		t.Errorf("sessions match by harness and id: got %d rows", len(rows))
	}
}

// Hooks report the vscode host,
// logs the copilot harness, and the session is one row.
func TestVSCodeHooksMeetCopilotLogs(t *testing.T) {
	s := usage.Snapshot{Now: testNow, Stats: usage.Stats{Sessions: []usage.SessionRow{
		{ID: "chat-1.jsonl", Harness: "copilot", Row: usage.Row{Cost: 2, Requests: 4, Last: testNow.Add(-time.Minute)}}}}}
	w := activity.Overview{Live: []activity.Live{{Harness: "vscode", Session: "chat-1", State: activity.LiveIdle, Seen: testNow}}}
	rows := WorkRows(s, w, testNow)
	if len(rows) != 1 || rows[0].Harness != "copilot" || rows[0].State != activity.LiveIdle || rows[0].Cost != 2 {
		t.Errorf("rows = %+v, want one copilot row with the hook state and the log cost", rows)
	}
}

// The hooks still say waiting,
// but the log shows the session went on after the wait began.
func TestALoggedRequestEndsWaiting(t *testing.T) {
	for _, tc := range []struct {
		name string
		last time.Duration // before testNow
		want activity.LiveState
	}{{"a request after the wait began", time.Minute, activity.LiveWorking}, {"no request since", 10 * time.Minute, activity.LiveWaiting}} {
		s := usage.Snapshot{Now: testNow, Stats: usage.Stats{Sessions: []usage.SessionRow{
			{ID: "s1", Harness: "claude", Row: usage.Row{Requests: 1, Last: testNow.Add(-tc.last)}}}}}
		w := activity.Overview{Live: []activity.Live{{Harness: "claude", Session: "s1", State: activity.LiveWaiting, Since: testNow.Add(-5 * time.Minute)}}}
		if rows := WorkRows(s, w, testNow); len(rows) != 1 || rows[0].State != tc.want {
			t.Errorf("%s: rows = %+v, want %s", tc.name, rows, tc.want)
		}
	}
}

func TestOldAndNamelessRunsReadAsSuch(t *testing.T) {
	runs := []activity.Run{{ID: "a", Task: "old", State: activity.RunStopped, Old: true, Updated: testNow.Add(-240 * time.Hour), Next: "ax resume a"},
		{ID: "b", Task: "nameless", State: activity.RunStopped, Updated: testNow}}
	table := RunTable(runs, testNow, false, true)
	for _, cell := range table.Rows[0] {
		for _, part := range cell {
			if part.Tone != ToneDim && part.Tone != ToneFaint {
				t.Errorf("an old run's %q is %v, want dim", part.Text, part.Tone)
			}
		}
	}
	if got := table.Rows[1][2].Plain(); got != "(unknown project)" {
		t.Errorf("a run with no recorded project shows %q", got)
	}
}

func TestWaitingSessionsComeFirst(t *testing.T) {
	w := activity.Overview{Live: []activity.Live{
		{Harness: "pi", Session: "i", State: activity.LiveIdle, Seen: testNow},
		{Harness: "pi", Session: "w1", State: activity.LiveWorking, Seen: testNow.Add(-time.Minute)},
		{Harness: "pi", Session: "w2", State: activity.LiveWorking, Seen: testNow},
		{Harness: "pi", Session: "q", State: activity.LiveWaiting, Seen: testNow.Add(-30 * time.Minute)},
	}}
	var order []string
	for _, r := range WorkRows(usage.Snapshot{Now: testNow}, w, testNow) {
		order = append(order, r.Session)
	}
	want := []string{"q", "w2", "w1", "i"}
	if len(order) != len(want) {
		t.Fatalf("order = %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}

func TestWorkTablesHaveNoProseGaps(t *testing.T) {
	w := activity.Overview{
		Live: []activity.Live{{Harness: "pi", Session: "q", Project: "/work/x", State: activity.LiveWaiting, Since: testNow.Add(-4 * time.Minute)}},
		Runs: []activity.Run{
			{Task: "fix the build", Host: "claude", State: activity.RunStopped, Updated: testNow.Add(-time.Hour), Steps: activity.Steps{Total: 4, Done: 1}, Next: "ax resume r1"},
			{Task: "no steps", Host: "codex", State: activity.RunInterrupted, Updated: testNow},
		},
	}
	for _, unicode := range []bool{true, false} {
		tables := []Table{SessionTable(WorkRows(workSnapshot(), w, testNow), testNow, unicode), RunTable(w.Runs, testNow, unicode, true)}
		for _, table := range tables {
			for _, row := range table.Rows {
				for _, cell := range row {
					testenv.CheckProse(t, "work table", cell.Plain())
				}
			}
		}
	}
}

func TestWorkSummary(t *testing.T) {
	w := activity.Overview{
		Live: []activity.Live{
			{Harness: "claude", Session: "a", State: activity.LiveWorking}, {Harness: "claude", Session: "b", State: activity.LiveWorking},
			{Harness: "codex", Session: "c", Project: "/p/agent-tricks", State: activity.LiveWaiting, Since: testNow.Add(-4 * time.Minute)},
		},
		Runs: []activity.Run{{State: activity.RunInterrupted}, {State: activity.RunStopped}, {State: activity.RunCompleted}, {State: activity.RunStopped, Old: true}},
	}
	w.Awake.Held = true
	want := "2 working · 1 waiting (codex agent-tricks 4m) · 2 runs unfinished · awake held"
	if got := WorkSummary(usage.Snapshot{}, w, testNow, true).Plain(); got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if got := WorkSummary(usage.Snapshot{}, activity.Overview{}, testNow, true); len(got) != 0 {
		t.Errorf("an empty overview should say nothing, got %q", got.Plain())
	}
}

// A session whose log shows a request after it began to wait is working, in
// the summary as in the table, so the two never disagree.
func TestWorkSummaryCountsFromTheMergedRows(t *testing.T) {
	s := usage.Snapshot{Now: testNow, Stats: usage.Stats{Sessions: []usage.SessionRow{
		{ID: "/logs/a.jsonl", Harness: "claude", Row: usage.Row{Requests: 3, Last: testNow.Add(-time.Minute)}},
	}}}
	w := activity.Overview{Live: []activity.Live{
		{Harness: "claude", Session: "a", State: activity.LiveWaiting, Since: testNow.Add(-10 * time.Minute)},
	}}
	if got, want := WorkSummary(s, w, testNow, true).Plain(), "1 working"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
}

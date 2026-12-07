package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/notify"
	"agenttricks/internal/testenv"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

type fakeActivity struct{ overview activity.Overview }

func (f fakeActivity) Read(context.Context) (activity.Overview, error) { return f.overview, nil }

func sampleOverview() activity.Overview {
	return activity.Overview{
		At: now,
		Live: []activity.Live{
			{Harness: "pi", Session: "a", Project: "/work/alpha", State: activity.LiveWaiting, Since: now.Add(-4 * time.Minute), Seen: now},
			{Harness: "codex", Session: "z", Project: "/work/beta", State: activity.LiveWorking, Since: now.Add(-time.Minute), Seen: now},
		},
		Runs: []activity.Run{{ID: "r1", Task: "fix the build", Host: "claude", State: activity.RunInterrupted, Updated: now.Add(-time.Hour),
			Steps: activity.Steps{Total: 4, Done: 1}, Next: "ax resume r1"}},
	}
}

func TestUsageActivityJSONFields(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	f.json = true
	req := f.request(map[string]string{"offline": "true", "range": "week"}, "activity")
	req.Activity = fakeActivity{sampleOverview()}
	if err := Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(f.out.Bytes(), &doc); err != nil {
		t.Fatalf("%v:\n%s", err, f.out.String())
	}
	for _, gone := range []string{"live", "recent_sessions"} {
		if _, ok := doc[gone]; ok {
			t.Errorf("%s is still in the document; sessions holds each session once", gone)
		}
	}
	var members struct {
		Sessions []map[string]any `json:"sessions"`
		Runs     []map[string]any `json:"runs"`
		Briefs   []any            `json:"briefs"`
		Hooks    []string         `json:"hooks"`
		Awake    map[string]any   `json:"awake"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &members); err != nil {
		t.Fatal(err)
	}
	if len(members.Runs) != 1 || members.Briefs == nil || members.Hooks == nil || members.Awake == nil {
		t.Errorf("overview members missing: %s", f.out.String())
	}
	if members.Runs[0]["next"] != "ax resume r1" {
		t.Errorf("run = %v", members.Runs[0])
	}
	if len(members.Sessions) != 2 {
		t.Fatalf("sessions = %v, want the two hook-only sessions (the logged one is an hour old)", members.Sessions)
	}
	if first := members.Sessions[0]; first["state"] != "waiting" || first["cost"] == nil || first["requests"] == nil {
		t.Errorf("first session = %v, want the waiting one first, with its log fields", first)
	}
}

// Activity reads
// only local state and logs, and neither work view notifies.
func TestWorkViewsQueryNoAccountAndSendNoAlert(t *testing.T) {
	for _, view := range []string{"activity", "tips"} {
		t.Run(view, func(t *testing.T) {
			f := newFixture(t)
			f.recordPi()
			flags := map[string]string{}
			if view == "tips" {
				flags["offline"] = "true" // tips keeps the account poll; the transport fails any request
			} else {
				f.env["OPENAI_API_KEY"] = "sk-never-sent"
				f.env["ANTHROPIC_API_KEY"] = "sk-never-sent"
			}
			req := f.request(flags, view)
			setOption(&req, "usage.budget.daily", "1")
			setOption(&req, "usage.budget.basis", "value")
			setOption(&req, "usage.budget.warn", "50")
			req.Notify = func(_ context.Context, m notify.Message) error {
				t.Errorf("%s sent a notification: %+v", view, m)
				return nil
			}
			if err := Run(context.Background(), req); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUsageTipsJSONIsAnArray(t *testing.T) {
	f := newFixture(t)
	f.json = true
	req := f.request(map[string]string{"offline": "true"}, "tips")
	req.Activity = fakeActivity{}
	if err := Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(f.out.String()); !strings.HasPrefix(got, "[") {
		t.Errorf("tips JSON = %q, want an array", got)
	}
}

func TestUsageTipsPlainIsOneLinePerTip(t *testing.T) {
	list := []tips.Tip{
		{ID: tips.HooksOff, Level: tips.LevelAct, Text: "hooks are off, so no session reports", Do: "ax hook on"},
		{ID: tips.PricesStale, Level: tips.LevelWarn, Text: "prices are 40 days old", Do: "ax models refresh", Screen: "models"},
	}
	for _, unicode := range []bool{true, false} {
		f := newFixture(t)
		req := f.request(nil, "tips")
		req.Out = ui.New(&f.out, ui.Caps{Width: 120, Unicode: unicode})
		showTips(req, list)
		lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
		if len(lines) != len(list) {
			t.Fatalf("unicode=%v: %d lines for %d tips:\n%s", unicode, len(lines), len(list), f.out.String())
		}
		for i, tip := range list {
			if !strings.Contains(lines[i], tip.Text) || !strings.HasSuffix(lines[i], tip.Do) {
				t.Errorf("line %d = %q, want the text and the command %q", i, lines[i], tip.Do)
			}
			testenv.CheckProse(t, "tips line", lines[i])
		}
	}
}

func TestTipLineCutsTheTextBeforeTheCommand(t *testing.T) {
	tip := tips.Tip{Level: tips.LevelWarn, Text: strings.Repeat("long ", 20), Do: "ax usage plans"}
	for _, width := range []int{30, 40, 60} {
		got := TipLine(tip, tip.Do, width, true)
		if !strings.HasSuffix(got.Plain(), tip.Do) || got.Width() > width {
			t.Errorf("width %d: %q (%d columns)", width, got.Plain(), got.Width())
		}
	}
}

// A long task is cut only at
// render time, with the terminal's own ellipsis and dot.
func TestTipLineIsASCIIWithoutUnicode(t *testing.T) {
	task := strings.Repeat("refactor the billing module ", 4)
	list := tips.For(tips.Facts{Work: activity.Overview{At: now, Loaded: true, Runs: []activity.Run{
		{Task: task, State: activity.RunStopped, Next: "ax resume r1", Updated: now}}}, Snapshot: usage.Snapshot{Now: now}}, 0)
	if len(list) != 1 || !strings.Contains(list[0].Text, task) {
		t.Fatalf("tips = %+v, want one holding the whole task", list)
	}
	limit := tips.Tip{Level: tips.LevelWarn, Text: "Claude weekly runs out in 2d" + tips.Sep + "resets in 3d", Do: "ax usage plans"}
	for _, tip := range []tips.Tip{list[0], limit} {
		for _, width := range []int{0, 50} {
			line := TipLine(tip, tip.Do, width, false).Plain()
			for _, r := range line {
				if r > 127 {
					t.Errorf("width %d: %q holds the non-ASCII %q", width, line, r)
				}
			}
			if width > 0 && tui.TextWidth(line) > width {
				t.Errorf("width %d: %q is wider", width, line)
			}
			testenv.CheckProse(t, "ascii tip", line)
		}
	}
	if got := TipLine(limit, limit.Do, 0, false).Plain(); !strings.Contains(got, "2d - resets in 3d") {
		t.Errorf("the clause separator is not the ASCII dot: %q", got)
	}
}

func TestActivityPlainShowsSessionsAndRuns(t *testing.T) {
	f := newFixture(t)
	req := f.request(map[string]string{"offline": "true"}, "activity")
	req.Activity = fakeActivity{sampleOverview()}
	if err := Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 working", "1 waiting", "ax runs", "ax resume r1", "fix the build"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("activity output lacks %q:\n%s", want, f.out.String())
		}
	}
}

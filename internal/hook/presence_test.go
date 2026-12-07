package hook

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/notify"
)

const presencePayload = `{"session_id":"s1","cwd":"/work/app","model":"opus"}`

func presenceOf(t *testing.T, d Deps) (activity.Presence, bool) {
	t.Helper()
	return activity.Load(activity.Path(d.StateDir, "claude", "s1"))
}

func TestPresenceFollowsHookEvents(t *testing.T) {
	cases := []struct {
		name      string
		events    []Event
		enabled   []Event
		want      activity.LiveState
		subagents int
		gone      bool
	}{
		{"session start is idle", []Event{EventSessionStart}, Events(), activity.LiveIdle, 0, false},
		{"a prompt is working", []Event{EventSessionStart, EventPrompt}, Events(), activity.LiveWorking, 0, false},
		{"permission needed is waiting", []Event{EventPrompt, EventInputNeeded}, Events(), activity.LiveWaiting, 0, false},
		{"compacting refreshes a waiting session", []Event{EventPrompt, EventInputNeeded, EventCompact}, Events(), activity.LiveWaiting, 0, false},
		{"compacting retains work and subagent count", []Event{EventPrompt, EventSubagentStop, EventCompact}, Events(), activity.LiveWorking, 1, false},
		{"a first compaction records presence", []Event{EventCompact}, Events(), activity.LiveIdle, 0, false},
		{"stop is idle again", []Event{EventPrompt, EventInputNeeded, EventStop}, Events(), activity.LiveIdle, 0, false},
		{"subagents are counted", []Event{EventPrompt, EventSubagentStop, EventSubagentStop}, Events(), activity.LiveWorking, 2, false},
		{"a new prompt restarts the count", []Event{EventPrompt, EventSubagentStop, EventStop, EventPrompt}, Events(), activity.LiveWorking, 0, false},
		{"session end forgets", []Event{EventPrompt, EventSessionEnd}, Events(), "", 0, true},
		{"a disabled event does nothing", []Event{EventPrompt, EventInputNeeded}, []Event{EventPrompt}, activity.LiveWorking, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			d := (&effects{}).deps(t, &now)
			for _, event := range tc.events {
				now = now.Add(time.Second)
				if err := Handle(t.Context(), event, "claude", strings.NewReader(presencePayload), Policy{Events: tc.enabled}, d); err != nil {
					t.Fatal(err)
				}
			}
			p, ok := presenceOf(t, d)
			if ok == tc.gone {
				t.Fatalf("presence present = %v, want gone = %v", ok, tc.gone)
			}
			if tc.gone {
				return
			}
			if p.State != tc.want || p.Subagents != tc.subagents || p.Dir != "/work/app" || p.Model != "opus" || p.Host != "claude" || p.Session != "s1" {
				t.Errorf("presence = %+v; want state %s, %d subagents", p, tc.want, tc.subagents)
			}
			if len(tc.enabled) == len(Events()) && !p.Seen.Equal(now) {
				t.Errorf("seen = %v, want %v", p.Seen, now)
			}
		})
	}
}

// TestWaitingEndsWhenWorkGoesOn covers the false waiting state: a granted
// permission shows as a tool call or a finished subagent, and the idle
// reminder a finished session gets asks nothing of the user.
func TestWaitingEndsWhenWorkGoesOn(t *testing.T) {
	type step struct {
		event Event
		kind  string
	}
	cases := []struct {
		name  string
		steps []step
		want  activity.LiveState
	}{
		{"a tool call after a permission prompt is working", []step{{EventPrompt, ""}, {EventInputNeeded, "permission_prompt"}, {EventTool, ""}}, activity.LiveWorking},
		{"a finished subagent after a prompt for input is working", []step{{EventPrompt, ""}, {EventInputNeeded, ""}, {EventSubagentStop, ""}}, activity.LiveWorking},
		{"a tool call leaves idle alone", []step{{EventSessionStart, ""}, {EventTool, ""}}, activity.LiveIdle},
		{"the idle reminder after a stop stays idle", []step{{EventPrompt, ""}, {EventStop, ""}, {EventInputNeeded, "idle_prompt"}}, activity.LiveIdle},
		{"a sign-in notice is not waiting", []step{{EventPrompt, ""}, {EventInputNeeded, "auth_success"}}, activity.LiveWorking},
		{"a dialog for the user is waiting", []step{{EventPrompt, ""}, {EventInputNeeded, "elicitation_dialog"}}, activity.LiveWaiting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			d := (&effects{}).deps(t, &now)
			for _, s := range tc.steps {
				now = now.Add(time.Second)
				payload := `{"session_id":"s1","notification_type":"` + s.kind + `"}`
				if err := Handle(t.Context(), s.event, "claude", strings.NewReader(payload), Policy{Events: Events()}, d); err != nil {
					t.Fatal(err)
				}
			}
			if p, _ := presenceOf(t, d); p.State != tc.want {
				t.Errorf("state = %s, want %s", p.State, tc.want)
			}
		})
	}
}

// Recording presence and notifying must not
// overlap, or on Windows the presence rename fails while the file is open.
func TestStopRecordsPresenceBeforeItNotifies(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	d := (&effects{}).deps(t, &now)
	if err := Handle(t.Context(), EventPrompt, "claude", strings.NewReader(presencePayload), Policy{Events: Events()}, d); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	var seen activity.LiveState
	var took time.Duration
	d.Notify = func(_ context.Context, m notify.Message) error {
		p, _ := presenceOf(t, d)
		seen, took = p.State, m.Took
		return nil
	}
	if err := Handle(t.Context(), EventStop, "claude", strings.NewReader(presencePayload), Policy{Events: Events()}, d); err != nil {
		t.Fatal(err)
	}
	if seen != activity.LiveIdle || took != time.Minute {
		t.Errorf("at the notification: state %q, took %v; want idle already and 1m", seen, took)
	}
}

func TestPresenceKeepsSinceUntilTheStateChanges(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	d := (&effects{}).deps(t, &now)
	run := func(event Event) {
		t.Helper()
		if err := Handle(t.Context(), event, "claude", strings.NewReader(presencePayload), Policy{Events: Events()}, d); err != nil {
			t.Fatal(err)
		}
	}
	run(EventPrompt)
	started := now
	now = now.Add(time.Minute)
	run(EventSubagentStop)
	if p, _ := presenceOf(t, d); !p.Since.Equal(started) || !p.Seen.Equal(now) {
		t.Errorf("since = %v seen = %v; want since %v seen %v", p.Since, p.Seen, started, now)
	}
}

func TestLegacyPromptFileStillGivesTheAge(t *testing.T) {
	cases := []struct {
		name    string
		content func(prompt time.Time) string
	}{
		{"bare integer", func(at time.Time) string { return strconv.FormatInt(at.UnixNano(), 10) }},
		{"presence json", func(at time.Time) string {
			return `{"host":"claude","session":"s1","state":"working","prompt":"` + at.Format(time.RFC3339Nano) + `"}`
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			d := (&effects{}).deps(t, &now)
			path := activity.Path(d.StateDir, "claude", "s1")
			if err := os.WriteFile(path, []byte(tc.content(now.Add(-90*time.Second))), 0o600); err != nil {
				t.Fatal(err)
			}
			h := handler{host: "claude", in: Input{Session: "s1"}, d: d}
			if got := h.takePromptAge(); got != 90*time.Second {
				t.Errorf("age = %v, want 1m30s", got)
			}
		})
	}
}

func TestPresenceWritesFast(t *testing.T) {
	now := time.Now()
	d := (&effects{}).deps(t, &now)
	start := time.Now()
	if err := Handle(t.Context(), EventPrompt, "claude", strings.NewReader(presencePayload), Policy{Events: Events()}, d); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > Budget {
		t.Errorf("a prompt hook took %v, over the %v budget", took, Budget)
	}
}

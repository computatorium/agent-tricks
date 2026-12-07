package hook

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agenttricks/internal/advise"
	"agenttricks/internal/awake"
	"agenttricks/internal/notify"
)

type effects struct {
	mu       sync.Mutex
	messages []notify.Message
	acquired []string
	expiries []time.Duration // how long after now each acquired owner lasts
	released []string
	out      strings.Builder
}

func (f *effects) deps(t *testing.T, now *time.Time) Deps {
	return Deps{
		Now:      func() time.Time { return *now },
		StateDir: t.TempDir(),
		Notify: func(_ context.Context, m notify.Message) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.messages = append(f.messages, m)
			return nil
		},
		Acquire: func(_ context.Context, o awake.Owner) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.acquired = append(f.acquired, o.Name)
			f.expiries = append(f.expiries, o.Until.Sub(o.Since))
			return nil
		},
		Release: func(_ context.Context, name string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.released = append(f.released, name)
			return nil
		},
		Suggest: func(in advise.Input) (advise.Suggestion, bool) {
			return advise.Suggestion{Effort: "high", Reason: "hard task"}, strings.Contains(in.Task, "flaky")
		},
		Out: &f.out,
	}
}

func fixture(t *testing.T, name string) *strings.Reader {
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReader(string(data))
}

func TestReadInputFixtures(t *testing.T) {
	cases := []struct {
		file string
		want Input
	}{
		{"claude-stop.json", Input{Session: "abc", Message: "Done.\nMore", Dir: "/work"}},
		{"claude-notification.json", Input{Session: "abc", Message: "Claude needs your permission to use Bash", Dir: "/work", Kind: "permission_prompt"}},
		{"codex-prompt.json", Input{Session: "019a", Prompt: "fix the flaky test", Model: "gpt-5", Dir: "/work"}},
		{"cursor-stop.json", Input{Session: "c9", Model: "auto"}},
	}
	for _, tc := range cases {
		got, err := ReadInput(t.Context(), fixture(t, tc.file))
		if err != nil || got != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.file, got, err, tc.want)
		}
	}
}

func TestReadInputBadAndHanging(t *testing.T) {
	if _, err := ReadInput(t.Context(), strings.NewReader("not json")); err == nil {
		t.Error("garbage accepted")
	}
	pr, _ := newBlockedReader()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := ReadInput(ctx, pr); err == nil || time.Since(start) > 200*time.Millisecond {
		t.Errorf("hanging stdin not abandoned: %v after %v", err, time.Since(start))
	}
}

func TestWorkingAwakeAndNotify(t *testing.T) {
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	f := &effects{}
	d := f.deps(t, &now)
	p := Policy{Events: Events(), Awake: AwakeWorking, Suggest: true, Context: true}

	if err := Handle(t.Context(), EventPrompt, "codex", fixture(t, "codex-prompt.json"), p, d); err != nil {
		t.Fatal(err)
	}
	if len(f.acquired) != 1 || f.acquired[0] != "working:codex:019a" {
		t.Fatalf("acquired %v", f.acquired)
	}
	if f.expiries[0] != awake.WorkingTTL {
		t.Fatalf("working owner lasts %v, want %v", f.expiries[0], awake.WorkingTTL)
	}
	if len(f.messages) != 1 || f.messages[0].Event != notify.EventSuggestion {
		t.Fatalf("messages %+v", f.messages)
	}
	if !strings.Contains(f.out.String(), "effort high") {
		t.Fatalf("context output %q", f.out.String())
	}

	now = now.Add(3 * time.Minute)
	stop := strings.NewReader(`{"session_id":"019a","last_assistant_message":"All done\nbye"}`)
	if err := Handle(t.Context(), EventStop, "codex", stop, p, d); err != nil {
		t.Fatal(err)
	}
	if len(f.released) != 1 || f.released[0] != "working:codex:019a" {
		t.Fatalf("released %v", f.released)
	}
	m := f.messages[1]
	if m.Event != notify.EventAgentFinished || m.Took != 3*time.Minute || m.Body != "All done" {
		t.Fatalf("finished message %+v", m)
	}
}

func TestSessionAwake(t *testing.T) {
	now := time.Now()
	f := &effects{}
	p := Policy{Events: Events(), Awake: AwakeSession}
	in := func() *strings.Reader { return strings.NewReader(`{"session_id":"s"}`) }
	for _, ev := range []Event{EventSessionStart, EventPrompt, EventStop, EventSessionEnd} {
		if err := Handle(t.Context(), ev, "claude", in(), p, f.deps(t, &now)); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.acquired) != 1 || f.acquired[0] != "session:claude:s" {
		t.Fatalf("acquired %v", f.acquired)
	}
	if f.expiries[0] != awake.SessionTTL {
		t.Fatalf("session owner lasts %v, want %v", f.expiries[0], awake.SessionTTL)
	}
	if len(f.released) != 2 {
		t.Fatalf("released %v", f.released)
	}
}

func TestInputNeededIsCritical(t *testing.T) {
	now := time.Now()
	f := &effects{}
	p := Policy{Events: Events()}
	if err := Handle(t.Context(), EventInputNeeded, "claude", fixture(t, "claude-notification.json"), p, f.deps(t, &now)); err != nil {
		t.Fatal(err)
	}
	if len(f.messages) != 1 || f.messages[0].Urgency != notify.UrgencyCritical {
		t.Fatalf("%+v", f.messages)
	}
}

func TestDisabledEventAndDefaultsDoNothing(t *testing.T) {
	now := time.Now()
	f := &effects{}
	d := f.deps(t, &now)
	if err := Handle(t.Context(), EventStop, "claude", fixture(t, "claude-stop.json"), Policy{Events: []Event{EventPrompt}}, d); err != nil {
		t.Fatal(err)
	}
	if err := Handle(t.Context(), EventPrompt, "codex", fixture(t, "codex-prompt.json"), Policy{Events: Events()}, d); err != nil {
		t.Fatal(err)
	}
	if len(f.messages)+len(f.acquired)+len(f.released) != 0 || f.out.Len() != 0 {
		t.Fatalf("acted: %+v %v %v %q", f.messages, f.acquired, f.released, f.out.String())
	}
}

func TestSlowActionDoesNotHoldTheHook(t *testing.T) {
	now := time.Now()
	f := &effects{}
	d := f.deps(t, &now)
	d.Notify = func(ctx context.Context, _ notify.Message) error { <-ctx.Done(); return ctx.Err() }
	ctx, cancel := context.WithTimeout(t.Context(), Budget)
	defer cancel()
	start := time.Now()
	_ = Handle(ctx, EventStop, "claude", fixture(t, "claude-stop.json"), Policy{Events: Events()}, d)
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("took %v", took)
	}
}

func TestParseAwakeAuto(t *testing.T) {
	if _, err := ParseAwakeAuto("sometimes"); err == nil || !strings.Contains(err.Error(), "off, working, session") {
		t.Fatal(err)
	}
}

func TestPanickingActionIsRecovered(t *testing.T) {
	now := time.Now()
	f := &effects{}
	d := f.deps(t, &now)
	d.Notify = func(context.Context, notify.Message) error { panic("boom") }
	err := Handle(t.Context(), EventStop, "claude", fixture(t, "claude-stop.json"), Policy{Events: Events()}, d)
	if err == nil {
		t.Fatal("panic went unreported")
	}
}

func TestAcquiredOwnersExpire(t *testing.T) {
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	var owners []awake.Owner
	f := &effects{}
	d := f.deps(t, &now)
	d.Acquire = func(_ context.Context, o awake.Owner) error { owners = append(owners, o); return nil }
	for _, c := range []struct {
		event Event
		auto  AwakeAuto
	}{{EventSessionStart, AwakeSession}, {EventPrompt, AwakeWorking}} {
		p := Policy{Events: Events(), Awake: c.auto}
		// Unparseable input must still produce an owner that expires.
		if err := Handle(t.Context(), c.event, "claude", strings.NewReader("not json"), p, d); err != nil {
			t.Fatal(err)
		}
	}
	if len(owners) != 2 {
		t.Fatalf("owners %+v", owners)
	}
	for _, o := range owners {
		if !o.Until.After(now) {
			t.Errorf("owner %s has no expiry", o.Name)
		}
	}
}

// Every harness's integration sends the Claude Code payload shape, so one
// payload must drive every harness name through prompt and stop.
func TestClaudeShapedPayloadForEveryHarness(t *testing.T) {
	const payload = `{"session_id":"s1","cwd":"/work","hook_event_name":"Stop","prompt":"fix the flaky test","message":"All done\nbye"}`
	for _, name := range []string{"claude", "codex", "pi", "opencode", "cursor", "zed", "vscode", "hermes", "antigravity"} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			f := &effects{}
			d := f.deps(t, &now)
			p := Policy{Events: Events(), Awake: AwakeWorking}
			if err := Handle(t.Context(), EventPrompt, name, strings.NewReader(payload), p, d); err != nil {
				t.Fatal(err)
			}
			if want := "working:" + name + ":s1"; len(f.acquired) != 1 || f.acquired[0] != want {
				t.Fatalf("acquired %v, want %s", f.acquired, want)
			}
			if err := Handle(t.Context(), EventStop, name, strings.NewReader(payload), p, d); err != nil {
				t.Fatal(err)
			}
			if len(f.messages) != 1 || f.messages[0].Body != "All done" || !strings.Contains(f.messages[0].Title, name) {
				t.Fatalf("messages %+v", f.messages)
			}
		})
	}
}

func TestInformationalNotificationsDoNotRequestInput(t *testing.T) {
	now := time.Now()
	for _, kind := range []string{"idle_prompt", "auth_success"} {
		f := &effects{}
		in := strings.NewReader(`{"session_id":"s","notification_type":"` + kind + `"}`)
		if err := Handle(t.Context(), EventInputNeeded, "claude", in, Policy{Events: Events()}, f.deps(t, &now)); err != nil {
			t.Fatal(err)
		}
		if len(f.messages) != 0 {
			t.Fatalf("%s notified: %+v", kind, f.messages)
		}
	}
}

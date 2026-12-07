package hook

import (
	"context"
	"slices"
	"time"

	"agenttricks/internal/activity"
)

// One small file per session records what the session is doing and when its
// last prompt came, so the stop hook can say how long the agent worked and the
// agents overview can say who is working. The directory is ax state: uninstall
// removes it.

// trackPresence is the one small atomic write a hook makes for the overview.
// Losing it only leaves the overview a moment stale, so a failure is returned
// for the caller to ignore like any other action's.
func (h handler) trackPresence(context.Context) error {
	return activity.Mark(h.d.StateDir, h.host, h.in.Session, h.update, h.d.Now())
}

func (h handler) update(p *activity.Presence) {
	if h.in.Dir != "" {
		p.Dir = h.in.Dir
	}
	if h.in.Model != "" {
		p.Model = h.in.Model
	}
	switch h.event {
	case EventSessionStart, EventStop:
		p.State = activity.LiveIdle
	case EventCompact:
		// A compaction can be automatic or requested between turns.
		if p.State == "" {
			p.State = activity.LiveIdle
		}
	case EventPrompt:
		p.State = activity.LiveWorking
		p.Prompt = h.d.Now()
		p.Subagents = 0
	case EventInputNeeded:
		if waitsForUser(h.in.Kind) {
			p.State = activity.LiveWaiting
		}
	case EventSubagentStop, EventTool:
		// Work went on, so whatever the session waited for was granted.
		if p.State == activity.LiveWaiting {
			p.State = activity.LiveWorking
		}
		if h.event == EventSubagentStop {
			p.Subagents++
		}
	}
}

// notWaiting are the notification kinds that ask nothing of the user: Claude
// Code sends idle_prompt a minute after a finished turn and auth_success after
// a sign-in (code.claude.com/docs/en/hooks, Notification matchers, checked
// 2026-11-20). Harnesses that name no kind wait for the user.
var notWaiting = []string{"idle_prompt", "auth_success"}

func waitsForUser(kind string) bool { return !slices.Contains(notWaiting, kind) }

// takePromptAge returns how long ago the last prompt was, or zero when unknown.
// It reads files of earlier versions too, which hold only the time.
func (h handler) takePromptAge() time.Duration {
	p, ok := activity.Load(activity.Path(h.d.StateDir, h.host, h.in.Session))
	if !ok || p.Prompt.IsZero() {
		return 0
	}
	return max(0, h.d.Now().Sub(p.Prompt))
}

func (h handler) clearState(context.Context) error {
	return activity.Forget(h.d.StateDir, h.host, h.in.Session)
}

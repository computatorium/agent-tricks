package hook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/advise"
	"agenttricks/internal/awake"
	"agenttricks/internal/enum"
	"agenttricks/internal/notify"
)

// Budget is how long a hook may run. CLAUDE.md R5 allows 50 ms in all, and
// process start takes part of it.
const Budget = 35 * time.Millisecond

// AwakeAuto is the awake.auto setting: when hooks hold the machine awake.
type AwakeAuto string

const (
	AwakeNever   AwakeAuto = "off"
	AwakeWorking AwakeAuto = "working" // from prompt to stop
	AwakeSession AwakeAuto = "session" // from session start to session end
)

// AwakeAutos lists every AwakeAuto.
func AwakeAutos() []AwakeAuto { return []AwakeAuto{AwakeNever, AwakeWorking, AwakeSession} }

// ParseAwakeAuto parses an awake.auto value.
func ParseAwakeAuto(text string) (AwakeAuto, error) {
	return enum.Parse("awake mode", text, AwakeAutos())
}

// Policy is what the user has switched on.
type Policy struct {
	Events  []Event // hook.events
	Awake   AwakeAuto
	Suggest bool // suggest.show is all: advice may reach hooks
	Context bool // hook.context is brief and the harness reads hook stdout as context
}

// Deps are the effects a hook can have. Tests replace them.
type Deps struct {
	Now      func() time.Time
	StateDir string // where session presence and prompt times are kept between hooks
	Notify   func(context.Context, notify.Message) error
	Acquire  func(context.Context, awake.Owner) error
	Release  func(context.Context, string) error
	Suggest  func(advise.Input) (advise.Suggestion, bool)
	Out      io.Writer // the harness's context channel; written only for Policy.Context
}

// Handle acts on one hook event. It reads input within ctx, runs the actions
// concurrently, and returns when they finish or ctx ends, whichever is first.
// Callers ignore the error: a failing hook must never disturb the harness.
func Handle(ctx context.Context, event Event, host string, in io.Reader, p Policy, d Deps) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("hook panicked") // exit status 2 would block the harness
		}
	}()
	if !slices.Contains(p.Events, event) {
		return nil
	}
	input, err := ReadInput(ctx, in)
	if err != nil {
		input = Input{} // a hook without readable input still releases and notifies
	}
	h := handler{event: event, host: host, in: input, p: p, d: d}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for _, action := range h.actions() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				// An unrecovered panic in a goroutine kills the process with
				// status 2, which Claude Code treats as a blocking hook.
				if recover() != nil {
					errs <- errors.New("hook action panicked")
				}
			}()
			errs <- action(ctx)
		}()
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-ctx.Done():
		return ctx.Err()
	}
	close(errs)
	var first error
	for e := range errs {
		if first == nil {
			first = e
		}
	}
	return first
}

type handler struct {
	event Event
	host  string
	in    Input
	p     Policy
	d     Deps
}

func (h handler) actions() []func(context.Context) error {
	var list []func(context.Context) error
	if h.holdsAwake() || h.releasesAwake() {
		list = append(list, h.awake)
	}
	switch h.event {
	case EventSessionStart, EventSubagentStop, EventTool, EventCompact:
		list = append(list, h.trackPresence)
	case EventStop:
		list = append(list, h.stopped)
	case EventInputNeeded:
		list = append(list, h.trackPresence, h.inputNeeded)
	case EventPrompt:
		list = append(list, h.trackPresence, h.prompted)
	case EventSessionEnd:
		list = append(list, h.clearState)
	}
	return list
}

func (h handler) owner(kind string) string {
	return fmt.Sprintf("%s:%s:%s", kind, h.host, h.in.Session)
}

func (h handler) holdsAwake() bool {
	return (h.event == EventSessionStart && h.p.Awake == AwakeSession) ||
		(h.event == EventPrompt && h.p.Awake == AwakeWorking)
}

func (h handler) releasesAwake() bool {
	return (h.event == EventSessionEnd && h.p.Awake != AwakeNever) ||
		(h.event == EventStop && h.p.Awake == AwakeWorking)
}

func (h handler) awake(ctx context.Context) error {
	if h.d.Acquire == nil || h.d.Release == nil {
		return nil
	}
	switch {
	case h.event == EventSessionStart:
		return h.d.Acquire(ctx, awake.SessionOwner(h.owner("session"), h.d.Now()))
	case h.event == EventPrompt:
		return h.d.Acquire(ctx, awake.WorkingOwner(h.owner("working"), h.d.Now()))
	case h.event == EventStop:
		return h.d.Release(ctx, h.owner("working"))
	}
	// Session end releases both kinds; a kind that was never held is a no-op.
	return errorsFirst(h.d.Release(ctx, h.owner("session")), h.d.Release(ctx, h.owner("working")))
}

func errorsFirst(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (h handler) prompted(ctx context.Context) error {
	if !h.p.Suggest || h.d.Suggest == nil || h.in.Prompt == "" {
		return nil
	}
	s, ok := h.d.Suggest(advise.Input{Task: h.in.Prompt, Host: h.host, Model: h.in.Model})
	if !ok {
		return nil
	}
	text := suggestionText(s)
	if h.p.Context && h.d.Out != nil {
		_, _ = fmt.Fprintln(h.d.Out, text) // a write error means the harness stopped reading; the notification below still goes out
	}
	return h.send(ctx, notify.Message{Event: notify.EventSuggestion, Title: "ax suggestion", Body: text, Urgency: notify.UrgencyLow})
}

func suggestionText(s advise.Suggestion) string {
	var parts []string
	if s.Model != "" && !strings.Contains(s.Reason, s.Model) { // say each thing once (R7)
		parts = append(parts, "model "+s.Model)
	}
	if s.Effort != "" {
		parts = append(parts, "effort "+s.Effort)
	}
	return "ax: consider " + strings.Join(parts, ", ") + ". " + s.Reason
}

// stopped records the stop, then notifies. The two run in turn: finished
// reads the presence file that trackPresence replaces, and on Windows a file
// that is open cannot be replaced.
func (h handler) stopped(ctx context.Context) error {
	return errors.Join(h.trackPresence(ctx), h.finished(ctx))
}

func (h handler) finished(ctx context.Context) error {
	took := h.takePromptAge()
	body := h.in.Message
	if body == "" {
		body = "The agent finished."
	}
	return h.send(ctx, notify.Message{Event: notify.EventAgentFinished, Title: h.title("finished"), Body: firstLine(body, 200), Took: took})
}

func (h handler) inputNeeded(ctx context.Context) error {
	if !waitsForUser(h.in.Kind) {
		return nil
	}
	body := h.in.Message
	if body == "" {
		body = "The agent is waiting for you."
	}
	return h.send(ctx, notify.Message{Event: notify.EventInputNeeded, Title: h.title("needs you"), Body: firstLine(body, 200), Urgency: notify.UrgencyCritical})
}

func (h handler) title(what string) string {
	if h.host == "" {
		return "ax: agent " + what
	}
	return "ax: " + h.host + " " + what
}

func (h handler) send(ctx context.Context, m notify.Message) error {
	if h.d.Notify == nil {
		return nil
	}
	m.Group = h.owner("hook")
	return h.d.Notify(ctx, m)
}

// firstLine returns the first non-empty line of text, cut to max runes.
func firstLine(text string, max int) string {
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			text = line
			break
		}
	}
	if r := []rune(text); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return text
}

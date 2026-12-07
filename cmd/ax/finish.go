package main

import (
	"context"
	"os"
	"strings"
	"time"

	"agenttricks/internal/awake"
	"agenttricks/internal/core"
	"agenttricks/internal/notify"
	"agenttricks/internal/record"
	"agenttricks/internal/settings"
)

const (
	reviewWorkflow  = "review"
	announceTimeout = 10 * time.Second
)

// announce tells the user a run ended, through the notify.* settings. The
// notification layer decides whether this event is switched on and long
// enough to matter, so a failure to notify never fails the run.
func (a app) announce(ctx context.Context, p core.Plan, r record.Run, runErr error, took time.Duration) {
	if a.env == nil {
		return
	}
	message := notify.Message{Event: notify.EventRunFinished, Title: "ax run finished", Body: p.Task, Urgency: notify.UrgencyNormal, Group: "ax-run", Took: took}
	switch {
	case runErr != nil && len(p.Checks) > 0 && strings.Contains(strings.ToLower(runErr.Error()), "check"):
		message.Event, message.Title, message.Urgency = notify.EventCheckFailed, "ax check failed", notify.UrgencyCritical
		message.Body = runErr.Error()
	case runErr != nil:
		message.Event, message.Title, message.Body, message.Urgency = notify.EventError, "ax run stopped", runErr.Error(), notify.UrgencyCritical
	case p.Workflow == reviewWorkflow:
		message.Event, message.Title = notify.EventReviewFinished, "ax review finished"
	}
	// The run's context is already over when a timeout or Ctrl-C ended it, and
	// that is when the user most needs to hear about it, so notify on a fresh one.
	ctx, cancel := freshContext(ctx)
	defer cancel()
	// A notification that cannot be sent must not change the run's result.
	_ = a.env.notify(ctx, message)
}

// holdAwake registers the run as a keep-awake owner (R3) unless awake.auto is
// off. The returned function releases it and is safe to call on every exit.
func (a app) holdAwake(ctx context.Context, id string, timeout time.Duration, cfg settings.Config) func() {
	if cfg.Option("awake.auto") == "off" {
		return func() {}
	}
	config, err := awakeConfig(cfg)
	if err != nil {
		a.logPrinter().Print("keep-awake not held:", err)
		return func() {}
	}
	name := "run:" + id
	now := time.Now()
	if err := awake.Acquire(ctx, awake.Owner{Name: name, PID: os.Getpid(), Since: now, Until: now.Add(timeout)}, config); err != nil {
		a.logPrinter().Print("keep-awake not held:", err)
		return func() {}
	}
	return func() {
		release, cancel := freshContext(ctx)
		defer cancel()
		if err := awake.Release(release, name); err != nil {
			a.logPrinter().Print("keep-awake not released:", err)
		}
	}
}

// freshContext is a short-lived context that keeps the values of ctx but not
// its cancellation, for work that must still happen after a stopped run.
func freshContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), announceTimeout)
}

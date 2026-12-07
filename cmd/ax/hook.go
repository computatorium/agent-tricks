package main

import (
	"context"
	"os"
	"strings"
	"time"

	"agenttricks/internal/advise"
	"agenttricks/internal/awake"
	"agenttricks/internal/dirs"
	"agenttricks/internal/enum"
	"agenttricks/internal/hook"
	"agenttricks/internal/notify"
	"agenttricks/internal/settings"
)

var hookCommand = command{
	name:     "hook",
	category: categoryHarness,
	summary:  "Install harness hooks and handle the events they report.",
	usage:    "[status] | on [HOST ...] [--events LIST] | off [HOST ...] | run EVENT",
	flags: []flagSpec{
		{"events", "LIST", "Events to handle; see hook.events"},
		{"dry-run", "", "Show what on or off would change"},
		{"json", "", "Write JSON"},
	},
	subs:        enumNames(hookActions()),
	defaultWord: string(hookStatus),
	gateExempt:  offOrStatus,
	run:         runHook,
}

// hookAction is a hook subcommand.
type hookAction string

const (
	hookStatus hookAction = "status"
	hookOn     hookAction = "on"
	hookOff    hookAction = "off"
	hookRun    hookAction = "run"
)

func hookActions() []hookAction { return []hookAction{hookStatus, hookOn, hookOff, hookRun} }

func runHook(ctx context.Context, e *env, o options) error {
	action := hookStatus
	if len(o.words) > 0 {
		// A harness calls run; if its name is misspelled the harness must still
		// not see an error, and a person at a terminal learns nothing from silence,
		// so only run is silent about its own failures.
		var err error
		if action, err = enum.Parse("hook action", o.words[0], hookActions()); err != nil {
			return err
		}
	}
	switch action {
	case hookRun:
		runHookEvent(ctx, e, o)
		return nil
	case hookOn:
		return hookInstall(ctx, e, o)
	case hookOff:
		return hookRemove(ctx, e, o)
	}
	return hookStatusReport(e, o)
}

// Start the hook deadline during package initialization so argument parsing and
// settings loading count toward the budget (R5).
var processStart = time.Now()

// Stop waiting at the hook deadline even if a settings read or event action is
// still running. A failed hook must let the harness continue (R5).
func runHookEvent(ctx context.Context, e *env, o options) {
	ctx, cancel := context.WithDeadline(ctx, processStart.Add(hook.Budget))
	defer cancel()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer func() { _ = recover() }() // a bug here must not become a harness error
		handleHookEvent(ctx, e, o)
	}()
	select {
	case <-finished:
	case <-ctx.Done(): // the settings load cannot be cancelled, so stop waiting for it
	}
}

func handleHookEvent(ctx context.Context, e *env, o options) {
	if len(o.words) < 2 {
		return
	}
	event, err := hook.ParseEvent(o.words[1])
	if err != nil {
		return
	}
	cfg, err := e.config()
	if err != nil || !cfg.Enabled("hook.run") {
		return
	}
	policy, deps, err := hookRuntime(cfg, e)
	if err != nil {
		return
	}
	_ = hook.Handle(ctx, event, e.host, os.Stdin, policy, deps) // a failing hook must stay silent
}

func hookRuntime(cfg settings.Config, e *env) (hook.Policy, hook.Deps, error) {
	var p hook.Policy
	var err error
	if p.Events, err = enum.ParseList("hook event", strings.Join(cfg.OptionList("hook.events"), ","), hook.Events()); err != nil {
		return p, hook.Deps{}, err
	}
	if p.Awake, err = hook.ParseAwakeAuto(cfg.Option("awake.auto")); err != nil {
		return p, hook.Deps{}, err
	}
	p.Suggest = cfg.Option("suggest.show") == "all"
	p.Context = cfg.Option("hook.context") == "brief" && hostReadsHookOutput(e.host)
	nc, err := notifyConfig(cfg)
	if err != nil {
		return p, hook.Deps{}, err
	}
	ac, err := awakeConfig(cfg)
	if err != nil {
		return p, hook.Deps{}, err
	}
	system := notify.System(true) // detached: the desktop service answers after the hook has returned
	return p, hook.Deps{
		Now:      time.Now,
		StateDir: hookStateDir(),
		Notify:   func(ctx context.Context, m notify.Message) error { return system.Send(ctx, m, nc) },
		Acquire:  func(ctx context.Context, o awake.Owner) error { return awake.Acquire(ctx, o, ac) },
		Release:  awake.Release,
		Suggest:  advise.Suggest,
		Out:      e.out,
	}, nil
}

// awakeConfig builds the typed awake.* settings.
func awakeConfig(cfg settings.Config) (awake.Config, error) {
	var c awake.Config
	var err error
	if c.Targets, err = awake.ParseTargets(cfg.Option("awake.inhibit")); err != nil {
		return c, err
	}
	if c.Power, err = awake.ParsePower(cfg.Option("awake.power")); err != nil {
		return c, err
	}
	c.BatteryFloor = cfg.OptionInt("awake.battery_floor")
	c.Timeout = cfg.OptionDuration("awake.timeout")
	c.Linger = cfg.OptionDuration("awake.linger")
	return c, nil
}

// hookStateDir is where hooks keep their small per-session files, inside ax's
// own state directory so uninstall removes them with the rest.
func hookStateDir() string {
	dir, err := dirs.StateOf(dirs.Hook)
	if err != nil {
		return "" // the handler then keeps no prompt times
	}
	return dir
}

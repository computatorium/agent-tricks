package main

import (
	"agenttricks/internal/failure"
	"context"
	"fmt"
	"os/signal"
	"strconv"
	"time"

	"agenttricks/internal/awake"
	"agenttricks/internal/enum"
	"agenttricks/internal/notify"
	"agenttricks/internal/process"
	"agenttricks/internal/ui"
)

var awakeCommand = command{
	name:     "awake",
	category: categorySystem,
	summary:  "Keep the computer awake while agents work.",
	usage:    "[status] | on [--for DURATION] [--while PID] [--inhibit LIST] [--power any|ac] [--elevate] | off",
	flags: []flagSpec{
		{"for", "DURATION", "Stay awake this long, such as 90m or 8h"},
		{"while", "PID", "Stay awake until this process exits"},
		{"inhibit", "LIST", "What to hold off: idle, display, disk, sleep, lid"},
		{"power", "any|ac", "Hold on any power source or only while plugged in"},
		{"elevate", "", "Allow changing the Windows lid-close power setting; ax awake off restores it"},
		{"json", "", "Write JSON"},
	},
	subs:        []string{string(awakeStatusAction), string(awakeOnAction), string(awakeOffAction), string(awakeHoldAction)},
	hiddenSubs:  []string{string(awakeHoldAction)},
	defaultWord: string(awakeStatusAction),
	gateExempt:  offOrStatus,
	run:         runAwake,
}

// awakeAction is the first word after ax awake.
type awakeAction string

const (
	awakeStatusAction awakeAction = "status"
	awakeOnAction     awakeAction = "on"
	awakeOffAction    awakeAction = "off"
	awakeHoldAction   awakeAction = "hold" // the detached holder process; not for people
)

// manualOwner is the owner name of an explicit ax awake on.
const manualOwner = "manual"

func runAwake(ctx context.Context, e *env, o options) error {
	action := awakeStatusAction
	if len(o.words) > 0 {
		action = awakeAction(o.words[0])
	}
	switch action {
	case awakeStatusAction:
		return awakeStatus(ctx, e, o)
	case awakeOnAction:
		return awakeOn(ctx, e, o)
	case awakeOffAction:
		if err := awake.Off(ctx); err != nil {
			return err
		}
		e.notifyAwake(ctx, "Keep-awake off")
		e.ui.Status(ui.StateOK, "keep-awake is off")
		return nil
	}
	return awakeHold(ctx) // the table admits no other word
}

// awakeHold is the detached holder process that on starts; it has no output.
func awakeHold(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, process.Signals()...)
	defer stop()
	return awake.Hold(ctx)
}

func awakeStatus(ctx context.Context, e *env, o options) error {
	state, err := awake.Status(ctx)
	if err != nil {
		return err
	}
	if o.has("json") {
		e.ui.JSON(state)
		return nil
	}
	held := "no"
	if state.Held {
		held = "yes"
	}
	pairs := [][2]string{{"held", held}}
	if len(state.Targets) > 0 {
		pairs = append(pairs, [2]string{"targets", enum.Join(state.Targets, ",")})
	}
	if state.Paused != "" {
		pairs = append(pairs, [2]string{"paused", state.Paused})
	}
	if !state.Until.IsZero() {
		pairs = append(pairs, [2]string{"timeout at", state.Until.Local().Format(time.DateTime)})
	}
	for _, owner := range state.Owners {
		pairs = append(pairs, [2]string{"owner", describeOwner(owner)})
	}
	for _, note := range state.Notes {
		pairs = append(pairs, [2]string{"unsupported", note})
	}
	for _, step := range state.Pending {
		pairs = append(pairs, [2]string{"pending", step})
	}
	e.ui.Pairs(pairs)
	return nil
}

func describeOwner(o awake.Owner) string {
	text := o.Name
	if o.PID > 0 {
		text += " (pid " + strconv.Itoa(o.PID) + ")"
	}
	if !o.Until.IsZero() {
		text += " until " + o.Until.Local().Format(time.DateTime)
	}
	return text
}

func awakeOn(ctx context.Context, e *env, o options) error {
	cfg, err := awakeFlagsConfig(e, o)
	if err != nil {
		return err
	}
	owner := awake.Owner{Name: manualOwner, Since: time.Now()}
	if o.has("for") {
		d, err := time.ParseDuration(o.get("for", ""))
		if err != nil || d <= 0 {
			return failure.New(fmt.Sprintf("cannot use --for %s", o.get("for", "")), "it takes a duration greater than zero").Misuse().WithHint("--for 90m")
		}
		owner.Until = owner.Since.Add(d)
	}
	if o.has("while") {
		pid, err := strconv.Atoi(o.get("while", ""))
		if err != nil || pid <= 0 {
			return failure.New(fmt.Sprintf("cannot use --while %s", o.get("while", "")), "it takes the ID of a running process").Misuse().WithHint("--while 12345")
		}
		owner.PID = pid
	}
	// Elevated steps run inside this foreground command, with the terminal
	// attached; hooks and the detached holder never set Elevate.
	if err := awake.Acquire(ctx, owner, cfg); err != nil {
		return err
	}
	e.notifyAwake(ctx, "Keep-awake on")
	return awakeStatus(ctx, e, o)
}

// awakeFlagsConfig starts from the awake.* settings and applies flag overrides.
func awakeFlagsConfig(e *env, o options) (awake.Config, error) {
	settings, err := e.config()
	if err != nil {
		return awake.Config{}, err
	}
	cfg, err := awakeConfig(settings)
	if err != nil {
		return cfg, err
	}
	if o.has("inhibit") {
		if cfg.Targets, err = awake.ParseTargets(o.get("inhibit", "")); err != nil {
			return cfg, err
		}
	}
	if o.has("power") {
		if cfg.Power, err = awake.ParsePower(o.get("power", "")); err != nil {
			return cfg, err
		}
	}
	cfg.Elevate = o.has("elevate")
	return cfg, nil
}

// notifyAwake announces a change; a notification failure never fails awake.
func (e *env) notifyAwake(ctx context.Context, title string) {
	if err := e.notify(ctx, notify.Message{Event: notify.EventAwakeChanged, Title: title}); err != nil {
		e.errUI.Note("note: notification not sent: " + err.Error())
	}
}

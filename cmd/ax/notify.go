package main

import (
	"agenttricks/internal/failure"
	"context"
	"fmt"
	"strings"
	"time"

	"agenttricks/internal/enum"
	"agenttricks/internal/notify"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

var notifyCommand = command{
	name:     "notify",
	category: categorySystem,
	summary:  "Send desktop and in-harness notifications.",
	usage:    "[status] | on [in|out|both] | off | test | send [--event NAME] [--title TEXT] [--urgency low|normal|critical] [--took DURATION] -- TEXT",
	flags: []flagSpec{
		{"event", "NAME", "Which event this is; it decides whether the notification is shown"},
		{"title", "TEXT", "Notification title"},
		{"urgency", "low|normal|critical", "How hard to try to be seen"},
		{"took", "DURATION", "How long the work ran; notify.after hides shorter ones"},
		{"channel", "in|out|both", "Override notify.channel for this notification"},
		{"json", "", "Write JSON"},
	},
	subs:        enumNames(notifyActions()),
	defaultWord: string(notifyStatus),
	gateExempt:  offOrStatus,
	run:         runNotify,
}

// notifyAction is a notify subcommand.
type notifyAction string

const (
	notifyStatus notifyAction = "status"
	notifyOn     notifyAction = "on"
	notifyOff    notifyAction = "off"
	notifyTest   notifyAction = "test"
	notifySend   notifyAction = "send"
)

func notifyActions() []notifyAction {
	return []notifyAction{notifyStatus, notifyOn, notifyOff, notifyTest, notifySend}
}

func runNotify(ctx context.Context, e *env, o options) error {
	action := notifyStatus
	if len(o.words) > 0 {
		var err error
		if action, err = enum.Parse("notify action", o.words[0], notifyActions()); err != nil {
			return err
		}
	}
	switch action {
	case notifyOn:
		return setNotifyChannel(ctx, e, o)
	case notifyOff:
		return writeNotifyChannel(ctx, e, notify.ChannelOff)
	case notifyTest:
		return testNotify(ctx, e, o)
	case notifySend:
		return sendNotify(ctx, e, o)
	}
	return notifyStatusReport(e, o)
}

// notifyConfig builds the typed notify.* settings.
func notifyConfig(cfg settings.Config) (notify.Config, error) {
	var c notify.Config
	var err error
	if c.Channel, err = notify.ParseChannel(cfg.Option("notify.channel")); err != nil {
		return c, err
	}
	if c.Events, err = enum.ParseList("notification event", strings.Join(cfg.OptionList("notify.events"), ","), notify.Events()); err != nil {
		return c, err
	}
	if c.Persist, err = notify.ParsePersist(cfg.Option("notify.persist")); err != nil {
		return c, err
	}
	if c.Terminal, err = notify.ParseTerminal(cfg.Option("notify.terminal")); err != nil {
		return c, err
	}
	c.Sound = cfg.Option("notify.sound") == "on"
	c.After = cfg.OptionDuration("notify.after")
	return c, nil
}

// notify sends m using the notify.* settings. Other commands call this to
// announce their own events, and treat a failure as non-fatal.
func (e *env) notify(ctx context.Context, m notify.Message) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}
	c, err := notifyConfig(cfg)
	if err != nil {
		return err
	}
	return notify.Send(ctx, m, c)
}

func writeNotifyChannel(ctx context.Context, e *env, channel notify.Channel) error {
	if err := settings.WriteContext(ctx, e.dir, e.profile, "notify.channel", string(channel), true); err != nil {
		return fmt.Errorf("set notify.channel: %w", err)
	}
	// The user's file was written; a harness, workflow or profile section may
	// still set another value, and saying "ok" then would be untrue (G-011).
	e.cfg = nil
	cfg, err := e.config()
	if err != nil {
		return err
	}
	if got := cfg.Option("notify.channel"); got != string(channel) {
		return failure.New("cannot change notify.channel", fmt.Sprintf("it is still %s, because it is also set at %s", got, cfg.Sources["notify.channel"])).WithHint("change or remove that line")
	}
	e.ui.Status(ui.StateOK, "notify.channel = "+string(channel))
	return nil
}

func setNotifyChannel(ctx context.Context, e *env, o options) error {
	channel := notify.ChannelBoth
	if len(o.words) > 1 {
		var err error
		if channel, err = notify.ParseChannel(o.words[1]); err != nil {
			return err
		}
		if channel == notify.ChannelOff {
			return failure.New("cannot switch notifications on to the channel off", "on takes in, out or both").Misuse().WithHint("ax notify off")
		}
	}
	return writeNotifyChannel(ctx, e, channel)
}

func notifyStatusReport(e *env, o options) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}
	c, err := notifyConfig(cfg)
	if err != nil {
		return err
	}
	n := notify.System(false)
	platform, binaries := n.Platform()
	available := n.Available()
	terminal := c.Terminal.Resolve(n.Getenv)
	if o.has("json") {
		e.ui.JSON(map[string]any{
			"channel": c.Channel, "events": c.Events, "persist": c.Persist, "sound": c.Sound,
			"terminal": terminal, "after": c.After.String(), "platform": platform,
			"desktop_available": available, "persist_note": notify.PersistNote(platform),
		})
		return nil
	}
	e.ui.Pairs([][2]string{
		{"channel", string(c.Channel)},
		{"events", enum.Join(c.Events, ",")},
		{"after", c.After.String()},
		{"terminal", string(terminal)},
		{"desktop", desktopSummary(platform, binaries, available)},
		{"persist", string(c.Persist) + ": " + notify.PersistNote(platform)},
	})
	if c.Channel == notify.ChannelOff {
		e.ui.Note("Notifications are off. Turn them on with: ax notify on")
	}
	return nil
}

func desktopSummary(platform notify.Platform, binaries []string, available bool) string {
	if platform == "" {
		return "not supported on this platform"
	}
	if !available {
		return string(platform) + ", but none of " + strings.Join(binaries, ", ") + " was found"
	}
	return string(platform) + " via " + binaries[0]
}

// testNotify uses the configured channel, or both when notifications are off,
// because asking for a test is itself the request to see one.
func testNotify(ctx context.Context, e *env, o options) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}
	c, err := notifyConfig(cfg)
	if err != nil {
		return err
	}
	if err := applyChannelFlag(&c, o, false); err != nil {
		return err
	}
	if c.Channel == notify.ChannelOff {
		c.Channel = notify.ChannelBoth
	}
	c.Events, c.After = notify.Events(), 0
	m := notify.Message{Event: notify.EventAgentFinished, Title: "ax test", Body: "If you can read this, ax notifications work."}
	if err := notify.Send(ctx, m, c); err != nil {
		return fmt.Errorf("send test notification: %w", err)
	}
	e.ui.Status(ui.StateOK, "sent a test notification on channel "+string(c.Channel))
	return nil
}

// applyChannelFlag lets --channel choose where a message goes. With keepOff the
// user's notify.channel=off wins, so a script cannot override the setting.
func applyChannelFlag(c *notify.Config, o options, keepOff bool) error {
	if !o.has("channel") || (keepOff && c.Channel == notify.ChannelOff) {
		return nil
	}
	channel, err := notify.ParseChannel(o.get("channel", ""))
	c.Channel = channel
	return err
}

func sendNotify(ctx context.Context, e *env, o options) error {
	if o.text() == "" {
		return failure.WrongArguments("notify send", "notify send --event error -- tests failed")
	}
	event, err := notify.ParseEvent(o.get("event", string(notify.EventCommandFinished)))
	if err != nil {
		return err
	}
	urgency, err := enum.Parse("urgency", o.get("urgency", string(notify.UrgencyNormal)), notify.Urgencies())
	if err != nil {
		return err
	}
	var took time.Duration
	if o.has("took") {
		if took, err = time.ParseDuration(o.get("took", "")); err != nil {
			return fmt.Errorf("--took: %w", err)
		}
	}
	cfg, err := e.config()
	if err != nil {
		return err
	}
	c, err := notifyConfig(cfg)
	if err != nil {
		return err
	}
	if err := applyChannelFlag(&c, o, true); err != nil {
		return err
	}
	m := notify.Message{Event: event, Title: o.get("title", ""), Body: o.text(), Urgency: urgency, Took: took}
	if !c.Allows(m) {
		e.ui.Note("not sent: notify.channel is off, the event is switched off in notify.events, or the work was shorter than notify.after")
		return nil
	}
	return notify.Send(ctx, m, c)
}

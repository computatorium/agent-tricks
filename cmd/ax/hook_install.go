package main

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/enum"
	"agenttricks/internal/hook"
	"agenttricks/internal/host"
	"agenttricks/internal/ui"
)

// hostReadsHookOutput reports whether a harness adds a hook's stdout to the
// model's context, which the host adapters know.
func hostReadsHookOutput(name string) bool { return host.HookContext(name) }

// hookHosts are the harnesses `ax hook on` and `status` consider: those named
// on the command line, else every installed harness that has a hook mechanism.
func hookHosts(o options) []string {
	if len(o.words) > 1 {
		return o.words[1:]
	}
	var names []string
	for _, info := range host.List() {
		if events, _ := host.HookSupport(info.Name); len(events) == 0 {
			continue
		}
		if status, err := host.Probe(info.Name); err == nil && status.Present {
			names = append(names, info.Name)
		}
	}
	return names
}

// hookEvents is the events to install: --events, else hook.events, limited to
// what the harness can report.
func hookEvents(e *env, o options, supported []hook.Event) ([]hook.Event, error) {
	text := o.get("events", "")
	if text == "" {
		cfg, err := e.config()
		if err != nil {
			return nil, err
		}
		text = strings.Join(cfg.OptionList("hook.events"), ",")
	}
	wanted, err := enum.ParseList("hook event", text, hook.Events())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(wanted, func(ev hook.Event) bool { return !slices.Contains(supported, ev) }), nil
}

func hookInstall(ctx context.Context, e *env, o options) error {
	names := hookHosts(o)
	if len(names) == 0 {
		return failure.New("cannot install hooks", "no harness with a hook mechanism was found on this computer").WithHint("ax hook on claude names one; ax hook shows what each harness supports")
	}
	var failures []error
	for _, name := range names {
		supported, note := host.HookSupport(name)
		if len(supported) == 0 {
			e.ui.Status(ui.StateWarn, fmt.Sprintf("%s: no hooks: %s", name, note))
			continue
		}
		events, err := hookEvents(e, o, supported)
		if err != nil {
			return err
		}
		changes, err := host.InstallHooks(ctx, name, events, o.has("dry-run"))
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
			continue
		}
		reportHookChanges(e, name, changes, o.has("dry-run"))
	}
	return errors.Join(failures...)
}

func hookRemove(ctx context.Context, e *env, o options) error {
	names := hookHosts(o)
	if len(o.words) <= 1 { // off with no names also cleans harnesses that are no longer detected
		names = nil
		for _, info := range host.List() {
			names = append(names, info.Name)
		}
	}
	var failures []error
	for _, name := range names {
		changes, err := host.RemoveHooks(ctx, name, o.has("dry-run"))
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
			continue
		}
		reportHookChanges(e, name, changes, o.has("dry-run"))
	}
	return errors.Join(failures...)
}

func reportHookChanges(e *env, name string, changes []string, dry bool) {
	if len(changes) == 0 {
		e.ui.Note(name + ": nothing to change")
		return
	}
	prefix := ""
	if dry {
		prefix = "would change: "
	}
	for _, change := range changes {
		e.ui.Status(ui.StateOK, fmt.Sprintf("%s: %s%s", name, prefix, change))
	}
}

type hookHostStatus struct {
	Host      string   `json:"host"`
	Supported []string `json:"supported"`
	Installed []string `json:"installed"`
	Note      string   `json:"note,omitempty"`
}

func hookStatusReport(e *env, o options) error {
	var rows []hookHostStatus
	for _, info := range host.List() {
		supported, note := host.HookSupport(info.Name)
		installed, err := host.HookStatus(info.Name)
		if err != nil {
			note = err.Error()
		}
		rows = append(rows, hookHostStatus{info.Name, eventNames(supported), eventNames(installed), note})
	}
	if o.has("json") {
		e.ui.JSON(rows)
		return nil
	}
	// Notes run long, so each sits on its own indented line under its row
	// instead of widening the table past the terminal.
	hostWidth, installedWidth := len("host"), len("installed")
	for _, r := range rows {
		hostWidth = max(hostWidth, len(r.Host))
		installedWidth = max(installedWidth, len(orNone(r.Installed)))
	}
	e.ui.Line("%-*s  %-*s  %s", hostWidth, "host", installedWidth, "installed", "available")
	for _, r := range rows {
		e.ui.Line("%-*s  %-*s  %s", hostWidth, r.Host, installedWidth, orNone(r.Installed), orNone(r.Supported))
		if r.Note != "" {
			e.ui.Paragraph("  ", "  ", r.Note)
		}
	}
	return e.ui.Err()
}

func eventNames(events []hook.Event) []string {
	names := make([]string, len(events))
	for i, ev := range events {
		names[i] = string(ev)
	}
	return names
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ",")
}

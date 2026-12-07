package main

import (
	"context"
	"os"
	"strings"
	"time"

	"agenttricks/internal/process"
	"agenttricks/internal/ui"
	usageapp "agenttricks/internal/usage/app"
)

// loginTimeout bounds a harness's sign-in: it waits on a person and a browser.
const loginTimeout = 15 * time.Minute

var usageCommand = command{
	name:     "usage",
	category: categoryUsage,
	summary:  "Show tokens and spend across providers, accounts, models and harnesses.",
	usage:    "[" + strings.Join(viewNames(), "|") + "] [--range today|7d|30d|all] [--filter TEXT] [--offline] [--json]\nax usage " + usageapp.ResetUsage,
	flags:    usageFlags(usageapp.CommandFlags()),
	run:      runUsage,
}

func viewNames() []string {
	var names []string
	for _, view := range usageapp.Views() {
		if view != usageapp.ViewResets {
			names = append(names, string(view))
		}
	}
	return names
}

// usageFlags turns the app's option list into command table rows.
func usageFlags(flags []usageapp.Flag) []flagSpec {
	specs := make([]flagSpec, len(flags))
	for i, f := range flags {
		specs[i] = flagSpec{f.Name, f.Value, f.Summary}
	}
	return specs
}

func runUsage(ctx context.Context, e *env, o options) error {
	req, err := usageRequest(e, o)
	if err != nil {
		return err
	}
	return usageapp.Run(ctx, req)
}

// usageRequest gathers what ax usage and the dashboard's card fallback need.
func usageRequest(e *env, o options) (usageapp.Request, error) {
	cfg, err := e.config()
	if err != nil {
		return usageapp.Request{}, err
	}
	flags := map[string]string{}
	for _, name := range usageapp.FlagNames() {
		if o.has(name) {
			flags[name] = o.get(name, "")
		}
	}
	stdin := ui.Detect(os.Stdin, os.Getenv, ui.ModeAuto).Terminal
	return usageapp.Request{
		Words: o.words, Flags: flags, Settings: cfg, Out: e.ui, Progress: e.errUI, In: os.Stdin,
		Interactive: stdin && e.ui.Caps().Terminal, Login: runLogin, Notify: e.notify, Project: e.dir,
	}, nil
}

// runLogin starts a harness's sign-in with the terminal handed to it.
func runLogin(ctx context.Context, argv []string) error {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	cmd := process.Command(ctx, argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	giveTerminal(cmd)
	if err := process.Start(cmd); err != nil {
		return err
	}
	defer passthroughEnd(cmd)() // forwards signals, then returns the terminal to ax
	return process.Wait(ctx, cmd)
}

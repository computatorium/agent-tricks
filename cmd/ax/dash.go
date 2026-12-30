package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash"
	"agenttricks/internal/failure"
	"agenttricks/internal/tui"
	usageapp "agenttricks/internal/usage/app"
)

var dashCommand = command{
	primary:  true,
	name:     "dash",
	category: categoryUsage,
	summary:  "Monitor agents in the terminal or browser.",
	usage:    "[web | --web] [--range today|7d|30d|all] [--filter TEXT] [--offline] [--json]",
	flags:    usageFlags(dashFlags()),
	run:      runDash,
}

// dashFlags are the usage options that make sense on a live screen. The
// logo follows the dash.logo setting there, so --logo is not offered.
func dashFlags() []usageapp.Flag {
	flags := []usageapp.Flag{{Name: "web", Summary: "Serve the dashboard locally and print its browser URL"}}
	for _, f := range usageapp.Flags() {
		if f.Name != "logo" {
			flags = append(flags, f)
		}
	}
	return flags
}

func runDash(ctx context.Context, e *env, o options) error {
	web := o.has("web")
	if len(o.words) > 0 {
		if len(o.words) != 1 || o.words[0] != "web" {
			return failure.New("cannot open the dashboard", fmt.Sprintf("unknown dashboard view %q", strings.Join(o.words, " "))).Misuse().WithHint("ax help dash")
		}
		web = true
		o.words = nil
	}
	req, err := usageRequest(e, o)
	if err != nil {
		return err
	}
	work := activity.NewReader(activity.Options{Current: e.dir})
	caps := e.ui.Caps()
	if !web && (o.has("json") || !dash.Interactive(os.Stdin, os.Stdout, os.Getenv, caps)) {
		return dash.RunPlain(ctx, req, work)
	}
	req.Base.LiveScan = true
	filter, err := usageapp.BuildFilter(req.Settings, req.Flags)
	if err != nil {
		return err
	}
	opts := dash.Options{
		Caps: caps, Settings: req.Settings, Filter: filter, Notify: req.Notify,
		Project: e.dir, Profile: e.profile, Host: e.host, Activity: work,
	}
	if web {
		opts.OpenUsage = o.has("range") || o.has("filter")
		return runWebDash(ctx, req, opts, o.has("json") || caps.JSON)
	}
	term, err := tui.Open(os.Stdin, os.Stdout, caps)
	if err != nil {
		req.Progress.Note("note: the terminal dashboard cannot start here (" + err.Error() + "); showing the overview")
		return dash.RunPlain(ctx, req, work)
	}
	session, err := req.Open()
	if err != nil {
		return errors.Join(err, term.Close())
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer term.RestoreOnSignal(func(os.Signal) { cancel() })()
	opts.Device, opts.Session = term, session
	runErr := dash.Run(ctx, opts)
	return errors.Join(runErr, session.Close())
}

func runWebDash(ctx context.Context, req usageapp.Request, opts dash.Options, json bool) error {
	session, err := req.Open()
	if err != nil {
		return err
	}
	opts.Session = session
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	runErr := dash.RunWeb(ctx, opts, func(address string) {
		if json {
			req.Out.JSON(map[string]string{"url": address})
		} else {
			req.Out.Line("%s", address)
		}
		if req.Out.Err() != nil {
			cancel()
		}
	})
	return errors.Join(runErr, req.Out.Err(), session.Close())
}

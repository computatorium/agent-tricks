package dash

import (
	"context"
	"errors"
	"os"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/notify"
	"agenttricks/internal/settings"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

// minInterval is the fastest the logs are checked, whatever dash.interval says.
const minInterval = 200 * time.Millisecond

// Options configure Run. Everything that touches the machine can be replaced.
type Options struct {
	Device    tui.Device // Run closes it when it returns
	Session   *app.Session
	Settings  settings.Config
	OpenUsage bool         // an explicit range or filter on web launch
	Filter    usage.Filter // the filter to open with, including its range; the zero Filter opens on usage.range
	Notify    func(context.Context, notify.Message) error
	Now       func() time.Time // time.Now

	// Where settings are read from and written to: the project, profile and
	// host the settings were loaded for.
	Project, Profile, Host string
	// Write saves one setting to the user config; nil uses settings.WriteContext.
	Write func(ctx context.Context, key, value string) error
	// WriteLayout saves a layout only while the effective value matches expected.
	WriteLayout func(ctx context.Context, expected, value string) error
	// Reload loads the settings again after a write; nil uses settings.LoadFor.
	Reload func() (settings.Config, error)

	// Caps are the capabilities the caller worked out for stdout (colour,
	// Unicode, motion), used by RunTerminal for the theme.
	Caps ui.Caps
	// Logo, when not empty, overrides dash.logo (the --logo flag).
	Logo string
	// Fallback runs instead of the dashboard when the terminal cannot show a
	// full-screen display (a legacy console); nil returns the error.
	Fallback func(context.Context) error

	// Activity supplies live session, run and keep-awake state on the refresh
	// goroutine. A nil reader leaves the activity snapshot unloaded.
	Activity *activity.Reader

	// Accounts reads and switches the accounts ax account manages; nil uses
	// the real ones, found from the session's home directory.
	Accounts Accounts

	// tipsFor picks the tips to show; tests replace it.
	tipsFor func(tips.Facts, int) []tips.Tip

	// beforeRefresh runs at the start of every refresh; tests use it.
	beforeRefresh func(context.Context)
}

func (o Options) withDefaults() Options {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.tipsFor == nil {
		o.tipsFor = tips.For
	}
	if o.Write == nil {
		o.Write = func(ctx context.Context, key, value string) error {
			return settings.WriteContext(ctx, o.Project, o.Profile, key, value, true)
		}
	}
	if o.WriteLayout == nil {
		o.WriteLayout = func(ctx context.Context, expected, value string) error {
			return settings.WriteLayoutContext(ctx, o.Project, o.Profile, o.Host, expected, value)
		}
	}
	if o.Reload == nil {
		o.Reload = func() (settings.Config, error) { return settings.LoadFor(o.Project, o.Profile, "", o.Host) }
	}
	return o
}

// Read the current session policy each time. Turning off account queries
// also turns off identity lookups on an already-open dashboard.
func (o Options) accounts() Accounts {
	if o.Accounts != nil {
		return o.Accounts
	}
	return realAccounts(o.Session.Config(), o.Project)
}

// realAccounts is ax account's manager for the machine the session reads. A
// manager that cannot be made reads as no accounts, so the screen is still
// useful; ax account says what is wrong.
func realAccounts(cfg app.Config, project string) Accounts {
	manager, err := login.New(login.Options{
		Home: cfg.Home, GOOS: cfg.GOOS, Project: project, Offline: cfg.Offline || !cfg.Accounts,
		Lookup: func(name string) (string, bool) { value := cfg.Env(name); return value, value != "" },
	})
	if err != nil {
		return noAccounts{}
	}
	return manager
}

// noAccounts is the Accounts of a machine where ax account cannot start.
type noAccounts struct{}

func (noAccounts) Status(string) ([]login.HarnessStatus, error) { return nil, nil }
func (noAccounts) UseForLaunch(_ context.Context, expected login.Account) error {
	return failure.New("cannot switch "+expected.Harness+" accounts", "ax account cannot start on this machine").
		WithHint("ax account status")
}

// Interactive reports whether the dashboard can run: both ends are terminals,
// the terminal is not dumb, and the caller's own detection (caps, taken from
// the output.* settings and the harness caller) says a terminal is wanted.
// output.mode=plain or json, and a harness on a pty, therefore get the card.
func Interactive(in, out *os.File, getenv func(string) string, caps ui.Caps) bool {
	return caps.Terminal && !caps.JSON && getenv("TERM") != "dumb" &&
		ui.Detect(in, getenv, ui.ModeAuto).Terminal && ui.Detect(out, getenv, ui.ModeAuto).Terminal
}

// RunTerminal opens the real terminal, restores it on every way out including
// termination signals, and runs the dashboard on it. It closes the session.
func RunTerminal(ctx context.Context, o Options) error {
	term, err := tui.Open(os.Stdin, os.Stdout, o.Caps)
	if err != nil {
		closeErr := o.Session.Close()
		if errors.Is(err, tui.ErrUnavailable) && o.Fallback != nil {
			return errors.Join(o.Fallback(ctx), closeErr)
		}
		return errors.Join(err, closeErr)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer term.RestoreOnSignal(func(os.Signal) { cancel() })()
	o.Device = term
	runErr := Run(ctx, o)
	if closeErr := o.Session.Close(); runErr == nil {
		runErr = closeErr
	}
	return runErr
}

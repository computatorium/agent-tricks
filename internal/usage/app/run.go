package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"agenttricks/internal/enum"
	"agenttricks/internal/notify"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// View is one ax usage subcommand.
type View string

const (
	ViewCard      View = "card"
	ViewPlans     View = "plans"
	ViewProviders View = "providers"
	ViewAccounts  View = "accounts"
	ViewModels    View = "models"
	ViewHarnesses View = "harnesses"
	ViewProjects  View = "projects"
	ViewSessions  View = "sessions"
	ViewSetup     View = "setup"
	ViewActivity  View = "activity"
	ViewTips      View = "tips"
	ViewClean     View = "clean"
	ViewResets    View = "resets"
)

// Views lists every View; the first is the default.
func Views() []View {
	return []View{ViewCard, ViewPlans, ViewProviders, ViewAccounts, ViewModels, ViewHarnesses, ViewProjects, ViewSessions, ViewActivity, ViewTips, ViewSetup, ViewClean, ViewResets}
}

// ParseView parses a subcommand word.
func ParseView(text string) (View, error) { return enum.Parse("usage subcommand", text, Views()) }

// Request is one ax usage invocation. Everything that touches the machine
// can be replaced for tests.
type Request struct {
	Words    []string          // the subcommand, if any
	Flags    map[string]string // the options that were given, by Flags() name
	Settings settings.Config
	Base     Config // injectable parts of the session; the zero value uses the real ones
	Out      *ui.Printer
	Progress *ui.Printer // progress and notes that are not results
	In       io.Reader   // answers to the sign-in offer
	// Login starts a harness's sign-in command with the terminal; nil means
	// the command is only printed.
	Login       func(ctx context.Context, argv []string) error
	Interactive bool // stdin and stdout are terminals, so questions may be asked
	Notify      func(context.Context, notify.Message) error
	// Activity reads the work in progress for the activity and tips views;
	// nil means the real reader.
	Activity ActivitySource
	Project  string // the project ax runs in; the activity reader marks the others' commands with --project
}

// Open builds the session a request asks for: --offline and --no-cache from
// the flags, everything else from the settings.
func (r Request) Open() (*Session, error) { return r.open(false) }

// open builds the session; offline forces it offline whatever the flags say.
func (r Request) open(offline bool) (*Session, error) {
	for _, key := range IgnoredProjectSettings(r.Settings) {
		r.Progress.Note("note: ignoring " + key + " from the project config; set it in your user config (ax config set " + key + " VALUE --user)")
	}
	c := r.Base.WithSettings(r.Settings)
	c.Offline = c.Offline || offline || flagOn(r.Flags, "offline")
	c.UseCache = !flagOn(r.Flags, "no-cache")
	return Open(c)
}

// localOnly reports whether a view reads only ax's state and the session logs:
// the activity view, which makes no account query.
func (v View) localOnly() bool { return v == ViewActivity }

// alerting reports whether a view may raise budget notifications. The work
// views only look; the card and the breakdowns are what a person runs to check.
func (v View) alerting() bool { return v != ViewActivity && v != ViewTips }

func flagOn(flags map[string]string, name string) bool {
	_, ok := flags[name]
	return ok
}

// Run runs ax usage.
func Run(ctx context.Context, r Request) error { return run(ctx, r, nil) }

// RunCard acquires the default usage report through the normal card pipeline,
// then renders it with card when human output was requested.
func RunCard(ctx context.Context, r Request, card func(usage.Snapshot, Config) error) error {
	return run(ctx, r, card)
}

func run(ctx context.Context, r Request, card func(usage.Snapshot, Config) error) error {
	if len(r.Words) > 0 && strings.EqualFold(strings.TrimSpace(r.Words[0]), string(ViewResets)) {
		return runResets(ctx, r)
	}
	if flagOn(r.Flags, "window") || flagOn(r.Flags, "at") {
		return resetUsageError("--window and --at apply only when recording gifted resets")
	}
	view := ViewCard
	switch len(r.Words) {
	case 0:
	case 1:
		var err error
		if view, err = ParseView(r.Words[0]); err != nil {
			return err
		}
	default:
		return fmt.Errorf("ax usage takes one subcommand (%s), got %q", enum.Join(Views(), ", "), strings.Join(r.Words, " "))
	}
	if view == ViewClean {
		return clean(r)
	}
	filter, err := BuildFilter(r.Settings, r.Flags)
	if err != nil {
		return err
	}
	session, err := r.open(view.localOnly())
	if err != nil {
		return err
	}
	defer session.Close() // the cache is an optimisation; the report is already written
	if err := refresh(ctx, r, session, view.alerting()); err != nil {
		return err
	}
	snapshot := session.Snapshot(filter)
	for _, entry := range session.RefusedKeys() {
		r.Progress.Note("note: usage.keys entry " + report.Clean(entry) + " was not used: another provider's own key variable list claims that variable")
	}
	if flagOn(r.Flags, "json") || r.Out.Caps().JSON {
		return writeJSON(ctx, r, view, snapshot)
	}
	if view == ViewCard && card != nil {
		return card(snapshot, session.Config())
	}
	return show(ctx, r, view, snapshot)
}

// refresh reads the logs with progress shown, then, with alerts, raises
// budget alerts.
func refresh(ctx context.Context, r Request, s *Session, alerts bool) error {
	done := r.Progress.Progress("reading usage logs")
	_, err := s.Refresh(ctx, nil)
	done()
	if err != nil || !alerts {
		return err
	}
	if _, err := s.RaiseAlerts(ctx, r.Notify); err != nil {
		r.Progress.Note("note: " + err.Error())
	}
	return nil
}

func clean(r Request) error {
	dir, err := usage.CacheDir()
	if err != nil {
		return err
	}
	removed, err := usage.Clean()
	if err != nil {
		return err
	}
	if flagOn(r.Flags, "json") || r.Out.Caps().JSON {
		return writeSafeJSON(r.Out, map[string]any{"directory": dir, "removed": nonNil(removed)})
	}
	report.Cleaned(r.Out, removed, dir)
	return nil
}

// show prints the human form of a view.
func show(ctx context.Context, r Request, view View, s usage.Snapshot) error {
	p := r.Out
	switch view {
	case ViewCard:
		report.Card(p, s, report.CardOptions{Logo: r.Flags["logo"]})
	case ViewPlans:
		report.Plans(p, s)
	case ViewProviders:
		report.Breakdown(p, s, report.ByProvider)
	case ViewModels:
		report.Breakdown(p, s, report.ByModel)
	case ViewHarnesses:
		report.Breakdown(p, s, report.ByHarness)
	case ViewProjects:
		report.Breakdown(p, s, report.ByProject)
	case ViewSessions:
		report.Breakdown(p, s, report.BySession)
	case ViewAccounts:
		accounts(p, s)
	case ViewActivity, ViewTips:
		return showWork(ctx, r, view, s)
	case ViewSetup:
		return setup(ctx, r, s)
	}
	return nil
}

// documentKeys are the top-level members of the JSON document each view
// writes; the card writes all of it.
var documentKeys = map[View][]string{
	ViewPlans:     {"plans", "plan_data"},
	ViewProviders: {"range", "providers"},
	ViewAccounts:  {"accounts"},
	ViewModels:    {"range", "models"},
	ViewHarnesses: {"range", "tools"},
	ViewProjects:  {"range", "projects"},
	ViewSessions:  {"range", "session_list"},
	ViewSetup:     {"harnesses"},
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// writeSafeJSON writes v with nothing a terminal could act on in its strings.
func writeSafeJSON(p *ui.Printer, v any) error {
	safe, err := report.SafeJSON(v)
	if err != nil {
		return fmt.Errorf("encode the usage document: %w", err)
	}
	p.JSON(safe)
	return nil
}

func writeJSON(ctx context.Context, r Request, view View, s usage.Snapshot) error {
	p := r.Out
	if view == ViewActivity || view == ViewTips {
		return workJSON(ctx, r, view, s)
	}
	document := report.Document(s)
	keys, partial := documentKeys[view]
	if !partial {
		return writeSafeJSON(p, document)
	}
	data, err := json.Marshal(document)
	if err != nil {
		return fmt.Errorf("encode the usage document: %w", err)
	}
	var whole map[string]json.RawMessage
	if err := json.Unmarshal(data, &whole); err != nil {
		return fmt.Errorf("decode the usage document: %w", err)
	}
	picked := map[string]json.RawMessage{}
	for _, key := range keys {
		picked[key] = whole[key]
	}
	return writeSafeJSON(p, picked)
}

// accounts lists every login and key ax can see with what it reported.
func accounts(p *ui.Printer, s usage.Snapshot) {
	p.Line("")
	p.Heading("Accounts" + report.Dot(p.Caps().Unicode) + report.RangeName(s.Stats.Range))
	if len(s.Accounts) == 0 {
		p.Note("no logins or API keys found; ax usage setup shows what ax can read")
		return
	}
	rows := make([][]string, len(s.Accounts))
	for i, a := range s.Accounts {
		rows[i] = []string{report.ProviderName(a.Provider), string(a.Kind), report.Clean(a.Plan), report.Clean(a.Display()),
			string(a.Reading.State), report.Clean(windowsText(a.Reading.Windows))}
	}
	p.Line("")
	// Where a credential was found is provenance: --json has it.
	p.Table([]string{"provider", "kind", "plan", "account", "reading", "limits"}, rows)
}

func windowsText(windows []usage.Window) string {
	parts := make([]string, len(windows))
	for i, w := range windows {
		parts[i] = w.Label + " " + report.Percent(w.Used)
	}
	return strings.Join(parts, ", ")
}

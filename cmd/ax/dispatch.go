package main

import (
	"agenttricks/internal/failure"
	"context"
	"io"
	"slices"
	"strings"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/ratings"
	"agenttricks/internal/ratings/refresh"
	"agenttricks/internal/settings"
)

// runCLI resolves the command a user typed, whether it is a table name, a
// shape, or an abbreviation, parses its arguments against the table and runs it.
func runCLI(ctx context.Context, args []string, out, log io.Writer) error {
	prefix, rest, err := splitSharedPrefix(args)
	if err != nil {
		return quietHookError(args, err)
	}
	if len(rest) == 0 {
		if len(prefix) != 0 {
			return failure.New("cannot find a command", "only shared options were given").Misuse().WithHint("ax help")
		}
		rest = []string{"help"}
	}
	switch rest[0] {
	case "--help", "-h":
		rest[0] = "help"
	case "--version":
		rest[0] = "version"
	}
	// A hook must never break the harness: setup failures end silently with
	// success, and the settings load for output is skipped to keep it fast.
	hook := len(rest) > 1 && rest[0] == "hook" && rest[1] == "run"
	if err := runResolved(ctx, prefix, rest, out, log, hook); err != nil && !hook {
		return err
	}
	return nil
}

// runResolved resolves, parses and runs one command. Every error it returns
// has the shape R14 asks for: an error that carries none of its own is named
// after the command that failed.
func runResolved(ctx context.Context, prefix, rest []string, out, log io.Writer, hook bool) error {
	e, err := newEnv(prefix, out, log)
	if err != nil {
		return failure.During("starting ax", err)
	}
	rest, err = e.resolve(rest, prefix)
	if err != nil {
		return failure.During("reading the command", err)
	}
	c := findIn(e.table, rest[0])
	e.cmd = c
	args := rest[1:]
	if c.name != "help" && c.asksForHelp(args) {
		return e.commandHelp(c, args, false)
	}
	return failure.During("ax "+c.name, e.invoke(ctx, c, args, hook))
}

// invoke parses a command's arguments, applies the checks every command
// shares (subcommand, feature switch, JSON) and runs it.
func (e *env) invoke(ctx context.Context, c *command, args []string, hook bool) error {
	o, err := e.parse(c, args)
	if err != nil {
		return err
	}
	if !hook {
		if err := c.checkSub(o.words); err != nil {
			return err
		}
		if err := e.scope(ctx, o); err != nil {
			return err
		}
		e.applyOutput()
		if err := e.checkGate(o); err != nil {
			return err
		}
	}
	noJSON := c.noJSON != nil && c.noJSON(c.effectiveWords(o.words))
	if noJSON && o.has("json") {
		invocation := c.name + " " + c.effectiveWords(o.words)[0]
		return failure.New("cannot write JSON for ax "+invocation, "it has no JSON form").Misuse().WithHint("ax %s", invocation)
	}
	if e.ui.Caps().JSON && c.hasFlag("json") && !noJSON {
		o.values["json"] = []string{"true"}
	}
	if err := c.run(ctx, e, o); err != nil {
		return err
	}
	return e.ui.Err()
}

// resolve turns what the user typed into a table command name followed by its
// arguments, expanding abbreviations.
func (e *env) resolve(words, prefix []string) ([]string, error) {
	if prefix == nil {
		prefix = e.prefix
	}
	return expandCommand(e.cwd, words, prefix, e.host, false, e.table)
}

// parse reads a command's arguments against its flag table and applies the
// shared flags to e. Raw commands get their arguments untouched.
func (e *env) parse(c *command, args []string) (options, error) {
	var o options
	if c.raw != nil && c.raw(args) {
		shared, _, err := sharedOptions(args)
		if err != nil {
			return o, err
		}
		o = options{raw: args, values: shared.values}
		return o, e.applyShared(o)
	}
	o, err := c.parseArgs(args)
	if err != nil {
		return o, err
	}
	return o, e.applyShared(o)
}

// scope is resolved once, before output settings and feature gates. For
// an automatic team this includes resolving the recommended workflow.
func (e *env) scope(ctx context.Context, o options) error {
	c := e.cmd
	e.workflow = o.get("workflow", "")
	e.userOnly = c.name == "config" && o.has("user")
	if c.name == "harness" && len(o.words) == 2 && o.words[0] == "native" && !o.has("host") {
		e.host = o.words[1]
	}
	if c.hasJob {
		a := app{dir: e.dir, o: o, env: e}
		req, rec, err := a.resolveJob(ctx, c.name)
		if err != nil {
			return err
		}
		e.job, e.recommendation = &req, rec
		e.workflow = core.PrimaryWorkflow(req.Workflow)
	}
	return nil
}

func (e *env) app(o options) (app, error) {
	c := e.cmd
	words := c.effectiveWords(o.words)
	o.words = words
	a := app{out: e.out, log: e.log, dir: e.dir, o: o, env: e, ui: e.ui}
	native := c.name == "harness" && words[0] == "native"
	if c.noTask && o.task != nil && !native {
		return a, a.showUsage(c.name)
	}
	if e.gateSkipped(o, words) {
		return a, nil
	}
	var err error
	a.cfg, err = e.config()
	return a, err
}

// gateSkipped names invocations that stay available when their feature is
// switched off: uninstalling, removing an integration and editing settings.
func (e *env) gateSkipped(o options, words []string) bool {
	c := e.cmd
	return c.gateExempt != nil && c.gateExempt(words)
}

// gateError reports a command whose feature switch is off.
func gateError(c *command, words []string, cfg settings.Config) error {
	if gate := c.gateName(words); gate != "" && !cfg.Enabled(gate) {
		return switchedOff(gate)
	}
	return nil
}

// switchedOff is the error for an invocation whose feature switch, such as
// models.refresh, is off.
func switchedOff(gate string) error {
	return failure.SwitchedOff(strings.ReplaceAll(gate, ".", " "), gate)
}

// checkGate runs the feature gate for every row before its handler, so a row
// that does not go through app still honours ax disable (G-002).
func (e *env) checkGate(o options) error {
	c := e.cmd
	words := c.effectiveWords(o.words)
	if c.raw != nil && o.raw != nil || e.gateSkipped(o, words) {
		return nil
	}
	cfg, err := e.config()
	if err != nil {
		return err
	}
	return gateError(c, words, cfg)
}

// effectiveWords puts the default subcommand word in front where the row has one.
func (c *command) effectiveWords(typed []string) []string {
	words := slices.Clone(typed)
	if c.defaultWord != "" && (len(words) == 0 || c.leadingDefault && !slices.Contains(c.subs, words[0])) {
		words = append([]string{c.defaultWord}, words...)
	}
	return words
}

// gateName is the feature switch that guards an invocation, or "" for none.
func (c *command) gateName(words []string) string {
	switch {
	case c.gate == gateNone:
		return ""
	case c.gate == gateWord && len(words) > 0:
		return c.name + "." + words[0]
	}
	return c.name
}

// models runs the matrix and inventory subcommands here and forwards the
// evidence subcommands (scores, ladder, prices, cost, recommend) to ratings.
func modelsRun(ctx context.Context, e *env, o options) error {
	if o.raw == nil {
		return legacy(func(ctx context.Context, a app) error { return a.models(ctx) })(ctx, e, o)
	}
	_, args, err := sharedOptions(o.raw)
	if err != nil {
		return err
	}
	if kind, rest, ok := evidenceRefreshArgs(args); ok {
		cfg, err := e.config()
		if err != nil {
			return err
		}
		if gate := "models.refresh"; !cfg.Enabled(gate) {
			return switchedOff(gate)
		}
		// The installed binary has no checkout to write into, so the
		// refreshed data goes to the cache unless a destination is named.
		named := slices.ContainsFunc(rest, func(arg string) bool {
			name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			return strings.HasPrefix(arg, "-") && slices.Contains([]string{"cache", "output", "scores", "help", "h"}, name)
		})
		if !named {
			rest = append(rest, "--cache")
		}
		return refreshEvidence(append([]string{kind}, rest...))
	}
	sub := evidenceWord(args)
	// Only the first occurrence is the subcommand; later ones may be task text.
	args = append([]string{sub}, slices.Delete(slices.Clone(args), slices.Index(args, sub), slices.Index(args, sub)+1)...)
	if sub == suggestWord {
		return modelsSuggest(ctx, e, args[1:])
	}
	cfg, err := e.config()
	if err != nil {
		return err
	}
	if gate := "models." + sub; !cfg.Enabled(gate) {
		return switchedOff(gate)
	}
	if sub == "recommend" && o.has("host") && !slices.ContainsFunc(args, func(s string) bool { return s == "--harness" || strings.HasPrefix(s, "--harness=") }) {
		label := o.get("host", "")
		if info, err := host.Lookup(label); err == nil {
			label = info.DisplayName
		}
		args = append(args, "--harness", label)
	}
	return ratings.Run(args, e.out, e.log, cfg.OptionDuration("models.stale_after"))
}

// refreshEvidence is the evidence refresh; tests replace it so no check
// reaches the network.
var refreshEvidence = refresh.Run

// evidenceRefreshArgs reads ax models refresh --evidence prices|scores [flags]:
// the dataset and the flags that are the refresh's own. ok is false for the
// inventory refresh, which has no --evidence.
func evidenceRefreshArgs(args []string) (kind string, rest []string, ok bool) {
	if len(args) == 0 || args[0] != "refresh" {
		return "", nil, false
	}
	for i := 1; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if value, found := strings.CutPrefix(args[i], "--evidence="); found {
			return value, slices.Delete(slices.Clone(args[1:]), i-1, i), true
		}
		if args[i] == "--evidence" && i+1 < len(args) {
			return args[i+1], slices.Delete(slices.Clone(args[1:]), i-1, i+1), true
		}
	}
	return "", nil, false
}

// quietHookError drops a prefix error for ax hook run, which must exit 0.
func quietHookError(args []string, err error) error {
	if slices.Contains(args, "hook") {
		return nil
	}
	return err
}

// suggestWord is the models subcommand that is ax suggest by another route.
const suggestWord = "suggest"

// modelsSuggest runs ax suggest for ax models suggest, parsing the arguments
// against the suggest row so both spellings take the same flags.
func modelsSuggest(ctx context.Context, e *env, args []string) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}
	if !cfg.Enabled("models.suggest") {
		return switchedOff("models.suggest")
	}
	e.cmd = &suggestCommand
	return e.invoke(ctx, e.cmd, args, false)
}

// modelWords are the arguments of ax models after any leading shared flags.
func modelWords(args []string) []string {
	if _, rest, err := sharedOptions(args); err == nil {
		return rest
	}
	return args
}

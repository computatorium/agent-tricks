package main

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"agenttricks/internal/login"
	"agenttricks/internal/process"
	"agenttricks/internal/project"
	"agenttricks/internal/record"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

// app is what handlers that predate the table work with: the writers, the
// project, the loaded settings and the parsed arguments.
type app struct {
	out, log io.Writer
	dir      string
	cfg      settings.Config
	o        options
	env      *env
	ui       *ui.Printer
}

func main() {
	if invocation, ok := login.ParseInvocation(os.Args[0]); ok {
		os.Exit(report(launchShim(invocation, os.Args[1:]), os.Stderr))
	}
	ctx, stop := notifyContext()
	defer stop()
	err := runCLI(ctx, os.Args[1:], os.Stdout, os.Stderr)
	ui.Restore()
	os.Exit(report(err, os.Stderr))
}

// report prints err on log in the one shape every ax message has (R14) and
// returns the exit status: 0, 1, or 2 for a mistake in how ax was called. A
// harness started by ax harness native keeps its own exit status and message.
func report(err error, log io.Writer) int {
	var native nativeExit
	if errors.As(err, &native) {
		return native.code
	}
	printer := ui.New(log, ui.Detect(log, os.Getenv, ui.ModeAuto))
	for _, line := range failure.Lines(err) {
		if strings.HasPrefix(line, "hint: ") {
			printer.Note(line)
			continue
		}
		printer.Line("%s", line)
	}
	return failure.Status(err)
}

// notifyContext cancels the context on Ctrl-C, on termination and, where the
// platform has it, on a closed terminal, so running children are stopped
// instead of orphaned.
func notifyContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), process.Signals()...)
}

func projectDirectory(o options, cwd string) (string, error) {
	path := o.get("project", cwd)
	if path == "" {
		return "", failure.MissingValue("project", "DIR")
	}
	dir, err := filepath.Abs(path)
	if err != nil || !o.has("project") {
		return dir, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", failure.File("use the project given with --project", dir, err)
	}
	if !info.IsDir() {
		return "", failure.New("cannot use the project given with --project", dir+" is a file, not a directory").WithHint("--project DIR")
	}
	return dir, nil
}

// showUsage is the error for a handler given arguments it cannot use.
func (a app) showUsage(name string) error {
	if c := findIn(a.env.table, name); c != nil {
		return failure.WrongArguments(name, name+" "+firstSyntax(c.usage))
	}
	return failure.WrongArguments(name, "help "+name)
}

// firstSyntax is the first line of a row's usage, which fits a hint.
func firstSyntax(usage string) string {
	first, _, _ := strings.Cut(usage, "\n")
	return first
}

// writeJSON writes v as the command's JSON result.
func (a app) writeJSON(v any) error {
	a.printer().JSON(v)
	return a.printer().Err()
}

func (a app) store() (record.Store, error) { return record.Open(a.dir) }

func (a app) recipe() error {
	words := a.o.words
	switch {
	case len(words) == 1 && words[0] == "list":
		if a.o.has("json") {
			return a.writeJSON(project.RecipeList())
		}
		rows := make([][]string, 0)
		for _, r := range project.RecipeList() {
			rows = append(rows, []string{r.Name, r.Direction})
		}
		a.ui.Table(nil, rows)
		return a.ui.Err()
	case len(words) == 2 && words[0] == "show":
		if v := project.Guidance(words[1]); v != "" {
			if a.o.has("json") {
				return a.writeJSON(project.Recipe{Name: settings.WorkflowName(words[1]), Direction: v})
			}
			a.ui.Line("%s", v)
			return a.ui.Err()
		}
	}
	return a.showUsage("recipe")
}

func (a app) agents(ctx context.Context) error {
	if len(a.o.words) != 1 || a.o.words[0] != "init" {
		return a.showUsage("agents")
	}
	text, err := project.InstructionsContext(ctx, a.dir, a.o.get("lang", ""), a.o.values["rule"], !a.o.has("dry-run"))
	if err == nil {
		a.ui.Line("%s", text)
	}
	return err
}

// printer is the standard-output printer. Tests build an app without an env,
// and get plain output.
func (a app) printer() *ui.Printer {
	if a.ui == nil {
		return ui.New(a.out, ui.Caps{Width: 80})
	}
	return a.ui
}

// logPrinter is the standard-error printer, for progress and notes that must
// stay out of results.
func (a app) logPrinter() *ui.Printer {
	if a.env == nil {
		return ui.New(a.log, ui.Caps{Width: 80})
	}
	return a.env.errUI
}

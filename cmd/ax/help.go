package main

import (
	"agenttricks/internal/failure"
	"context"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/guide"
	"agenttricks/internal/measure"
	"agenttricks/internal/ratings"
	"agenttricks/internal/ui"
)

const version = "0.1.0"

var helpCommand = command{
	name: "help", category: categorySystem, gate: gateNone,
	summary: "List commands and guides, or show one.", usage: "[COMMAND | GUIDE] [--json]",
	raw: func([]string) bool { return true },
	run: func(ctx context.Context, e *env, o options) error { return e.help(o.raw) },
}

var versionCommand = command{
	name: "version", category: categorySystem, gate: gateNone,
	summary: "Print the ax version.", usage: "",
	run: func(ctx context.Context, e *env, o options) error { e.ui.Line("ax %s", version); return nil },
}

// help answers ax help [COMMAND] [--json]. A command word may be an alias.
func (e *env) help(args []string) error {
	_, args, err := sharedOptions(args)
	if err != nil {
		return err
	}
	asJSON := e.ui.Caps().JSON
	var words []string
	for _, arg := range args {
		switch arg {
		case "--":
			arg = ""
		case "--json":
			asJSON = true
			continue
		}
		if arg == "" {
			break
		}
		words = append(words, arg)
	}
	if len(words) == 0 {
		if asJSON {
			e.ui.JSON(e.helpJSON())
			return e.ui.Err()
		}
		e.overview()
		return e.ui.Err()
	}
	// A guide is found by its own name; a name that is also a command shows
	// the command's syntax and then the guide.
	if topic, ok := guide.Lookup(words[0]); ok && len(words) == 1 && findIn(e.table, words[0]) == nil {
		return e.topicHelp(topic, asJSON)
	}
	resolved, err := e.resolve(words, nil)
	if err != nil {
		if near := failure.Nearest(words[0], guide.Names()); near != "" && len(words) == 1 {
			return failure.New(fmt.Sprintf("unknown command or guide %q", words[0]), "no command or guide has that name").
				Misuse().WithHint("ax help %s is the nearest guide; ax help guides lists them all", near)
		}
		return err
	}
	return e.commandHelp(findIn(e.table, resolved[0]), resolved[1:], asJSON)
}

func (e *env) overview() {
	p := e.ui
	p.Heading("ax " + p.Glyph(ui.GlyphDash) + " agent tricks")
	p.Line("")
	p.Pairs([][2]string{
		{`ax plan .x2 review -- "Review the patch"`, "Plan two reviewers"},
		{"ax dash web --offline", "Open the local dashboard"},
	})
	p.Line("")
	var rows [][]string
	for _, c := range e.table {
		if c.primary {
			rows = append(rows, []string{c.name, c.summary})
		}
	}
	p.Table(nil, rows)
	p.Line("")
	p.Note("ax help COMMAND    ax help commands    ax help guides")
	p.Note("Shared options   --project DIR    --host NAME    --profile NAME")
}

type helpEntry struct {
	Name        string     `json:"name"`
	Primary     bool       `json:"primary,omitempty"`
	Category    category   `json:"category"`
	Summary     string     `json:"summary"`
	Usage       string     `json:"usage"`
	Subcommands []string   `json:"subcommands,omitempty"`
	Flags       []flagJSON `json:"flags,omitempty"`
}

type flagJSON struct {
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	Summary string `json:"summary"`
}

func entryOf(c *command) helpEntry {
	entry := helpEntry{Name: c.name, Primary: c.primary, Category: c.category, Summary: c.summary, Usage: c.usage, Subcommands: c.subs}
	for _, spec := range c.flags {
		entry.Flags = append(entry.Flags, flagJSON{spec.name, spec.value, spec.summary})
	}
	return entry
}

func (e *env) helpJSON() []helpEntry {
	entries := make([]helpEntry, len(e.table))
	for i, c := range e.table {
		entries[i] = entryOf(c)
	}
	return entries
}

// commandHelp prints the syntax of one command. Model evidence commands have
// their own flags, which the ratings package describes.
func (e *env) commandHelp(c *command, rest []string, asJSON bool) error {
	if c == nil {
		return failure.UnknownCommand("", nil)
	}
	if c.raw != nil && c.name == "models" {
		if sub := evidenceWord(rest); sub == suggestWord {
			return e.commandHelp(&suggestCommand, nil, asJSON)
		} else if sub != "" {
			return ratings.Run([]string{sub, "--help"}, e.out, e.log, 0)
		}
	}
	if asJSON {
		e.ui.JSON(entryOf(c))
		return e.ui.Err()
	}
	p := e.ui
	p.Line("ax %s %s", c.name, c.usage)
	p.Line("%s", c.summary)
	if len(c.flags) > 0 {
		p.Line("")
		rows := make([][2]string, len(c.flags))
		for i, spec := range c.flags {
			name, summary := flagLine(spec)
			rows[i] = [2]string{"  " + name, summary}
		}
		p.Pairs(rows)
	}
	p.Line("")
	p.Note("Shared options: --project DIR, --host NAME, --profile NAME.")
	if topic, ok := guide.ForCommand(c.name); ok {
		if topic.Name != c.name {
			p.Note("Guide: ax help " + topic.Name)
			return p.Err()
		}
		p.Line("")
		return e.topicHelp(topic, false)
	}
	return p.Err()
}

// forwardedModelWords are the models subcommands that leave the table's
// parsing: the evidence ones go to ratings and suggest to the suggest command.
var forwardedModelWords = []string{"scores", "ladder", "prices", "cost", "recommend", suggestWord}

// evidenceWord returns the model evidence subcommand in args, if any, looking
// past leading flags so that "models --json scores" works like "models scores".
func evidenceWord(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if name, ok := strings.CutPrefix(arg, "--"); ok {
			if key, _, inline := strings.Cut(name, "="); isShared(key) && !inline {
				i++
			}
			continue
		}
		if slices.Contains(forwardedModelWords, arg) {
			return arg
		}
		return ""
	}
	return ""
}

// bench measures ax with the benchmark package. Its flags are its own.
func (e *env) bench(ctx context.Context, o options) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}
	if !cfg.Enabled("bench") {
		return switchedOff("bench")
	}
	return measure.CommandContext(ctx, o.raw, e.out)
}

// enumNames are the words of a subcommand enum, for a row's subs.
func enumNames[T ~string](values []T) []string {
	names := make([]string, len(values))
	for i, value := range values {
		names[i] = string(value)
	}
	return names
}

// offOrStatus marks the invocations of an invasive feature (hooks, keep-awake,
// notifications) that stay available when the feature is disabled: a user who
// disabled it must still be able to stop it and to see its state.
func offOrStatus(words []string) bool {
	return len(words) == 0 || words[0] == "off" || words[0] == "status"
}

// removing marks the invocations that stay available when their command is off.
func removing(words []string) bool {
	return len(words) > 0 && (words[0] == "remove" || words[0] == "uninstall")
}

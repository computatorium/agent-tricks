package main

import (
	"agenttricks/internal/failure"
	"context"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/core"
)

// category groups commands in help and docs.
type category string

const (
	categoryWork     category = "Work"
	categoryResearch category = "Research"
	categoryModels   category = "Models"
	categoryUsage    category = "Usage"
	categorySystem   category = "System"
	categoryHarness  category = "Harness"
	categorySettings category = "Settings"
)

// categories lists every category in help order.
var categories = []category{categoryWork, categoryResearch, categoryModels, categoryUsage, categorySystem, categoryHarness, categorySettings}

// flagSpec describes one option of a command. An empty value makes it a switch.
type flagSpec struct{ name, value, summary string }

// command is one row of the command table (CLAUDE.md R12). Help, docs, feature
// switches, parsing and dispatch all read it.
type command struct {
	name     string
	category category
	summary  string
	usage    string // the words after "ax NAME"
	flags    []flagSpec
	// subs are the subcommand words. Each has its own feature switch
	// (NAME.SUB) unless the row is gateName or gateNone.
	subs []string
	// hiddenSubs are subcommands ax calls itself, left out of messages.
	hiddenSubs []string
	// defaultWord stands in when no subcommand word is given. With
	// leadingDefault it is also put in front of a first word that is not a
	// subcommand, so ax research "question" means ax research search "question".
	defaultWord    string
	leadingDefault bool
	gate           gatePolicy
	// gateExempt names invocations that stay available when the command is
	// switched off, such as removing an integration.
	gateExempt func(words []string) bool
	// noTask says the row takes no words after "--"; hasJob says it plans a
	// team, so its shape, workflow and task words are read before it runs.
	noTask, hasJob bool
	// noJSON names invocations of a row that takes --json elsewhere but not
	// here, so output.mode=json does not inject it into them.
	noJSON func(words []string) bool
	// raw preserves the original argument list for commands with their own
	// parser. The dispatcher also reads shared flags into the environment.
	raw func(args []string) bool
	// verbatim says that every later argument is a word, not a flag, once the
	// words so far satisfy it. Only "--" still ends the words.
	verbatim func(words []string) bool
	// bare names flags that may stand without their value, such as the shared
	// --project, which then means the project ax is run in.
	bare []string
	// run receives the arguments already parsed against flags. It must not
	// refer to its own command variable, which would be an initialization
	// cycle; the row it belongs to is env.cmd and the table is env.table.
	run func(ctx context.Context, e *env, o options) error
}

// allCommands collects the rows used for dispatch and help.
// It is a function so that run functions can be wired in without a cycle.
func allCommands() []*command {
	return []*command{
		&planCommand, &expandRow, &runCommand, &resumeCommand, &progressCommand, &applyCommand, &historyCommand, &evalCommand,
		&goalCommand, &migrateCommand, &benchCommand, &recipeCommand, &langCommand, &agentsCommand,
		&researchCommand, &modelsCommand, &suggestCommand, &usageCommand, &dashCommand,
		&pathsCommand, &awakeCommand, &notifyCommand, &resetCommand, &doctorCommand, &helpCommand, &versionCommand,
		&hookCommand, &harnessCommand, &skillCommand, &installCommand, &uninstallCommand, &accountCommand,
		&configCommand, &enableCommand, &disableCommand, &aliasRow, &profileCommand, &promptCommand, &userCommand, &featuresCommand,
	}
}

// sharedFlags are accepted by every command, before or after its name.
var sharedFlags = []flagSpec{
	{"project", "DIR", "Work on the project in DIR"},
	{"host", "NAME", "Act for this harness"},
	{"profile", "NAME", "Use this settings profile"},
}

func isShared(name string) bool {
	return slices.ContainsFunc(sharedFlags, func(spec flagSpec) bool { return spec.name == name })
}

func findIn(table []*command, name string) *command {
	for _, c := range table {
		if c.name == name {
			return c
		}
	}
	return nil
}

func (c *command) flag(name string) (flagSpec, bool) {
	for _, spec := range slices.Concat(c.flags, sharedFlags) {
		if spec.name == name {
			return spec, true
		}
	}
	return flagSpec{}, false
}

func (c *command) hasFlag(name string) bool { _, ok := c.flag(name); return ok }

func (c *command) bareAllowed(name string) bool { return slices.Contains(c.bare, name) }

// flagLine formats one option for help.
func flagLine(spec flagSpec) (name, summary string) {
	name = "--" + spec.name
	if spec.value != "" {
		name += " " + spec.value
	}
	return name, spec.summary
}

// unknownCommand explains a word that is no command, shape or alias.
func unknownCommand(word string, table []*command) error {
	names := make([]string, len(table))
	for i, c := range table {
		names[i] = c.name
	}
	if word = strings.TrimSpace(word); looksLikeBrokenShape(word) {
		if _, err := core.ParseShape(word); err != nil {
			return failure.New(fmt.Sprintf("unknown command %q", word), "it is no command, and as a team shape it is malformed: "+err.Error()).
				Misuse().WithHint("ax 2x5 build -- TASK is a valid shape; ax help start explains shapes")
		}
	}
	return failure.UnknownCommand(word, names)
}

// checkSub rejects a first word that is not one of the row's subcommands, with
// the nearest name when one is close. Rows that read free text as their first
// word (leadingDefault) and rows without subcommands accept anything.
func (c *command) checkSub(words []string) error {
	if len(c.subs) == 0 || c.leadingDefault || len(words) == 0 || slices.Contains(c.subs, words[0]) {
		return nil
	}
	return failure.UnknownSubcommand(c.name, words[0], c.publicSubs())
}

// publicSubs are the subcommands a person types; hidden ones are internal.
func (c *command) publicSubs() []string {
	return slices.DeleteFunc(slices.Clone(c.subs), func(sub string) bool { return slices.Contains(c.hiddenSubs, sub) })
}

// looksLikeBrokenShape is a word that starts like a shape (a digit or a dot)
// yet is not one, such as 2y5.
func looksLikeBrokenShape(word string) bool {
	return word != "" && (word[0] == '.' || word[0] >= '0' && word[0] <= '9')
}

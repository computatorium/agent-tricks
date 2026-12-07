package main

// The command table rows for the commands that predate the table. Each row
// owns its flags: help, parsing and validation all read them, so a flag is
// described once. Handlers are the app methods in the sibling files.

import (
	"context"
	"slices"
)

// gatePolicy says which feature switch an ax enable/disable can turn off.
type gatePolicy int

const (
	gateWord gatePolicy = iota // NAME or NAME.SUBCOMMAND
	gateName                   // NAME only
	gateNone                   // always available
)

func flags(groups ...[]flagSpec) []flagSpec {
	var all []flagSpec
	for _, g := range groups {
		all = append(all, g...)
	}
	return all
}

var jsonFlag = []flagSpec{{"json", "", "Write JSON"}}
var userFlag = []flagSpec{{"user", "", "Use the user settings file instead of the project's"}}
var dryRunFlag = []flagSpec{{"dry-run", "", "Show what would happen and change nothing"}}

var inventoryFlags = []flagSpec{
	{"endpoint", "URL", "Model inventory endpoint"},
	{"account", "SCOPE", "Inventory account scope"},
	{"provider", "NAME", "Provider whose models to use"},
	{"route", "NAME", "Route to the provider"},
	{"api", "openai|ollama", "Inventory API"},
}

var planFlags = flags([]flagSpec{
	{"shape", "SHAPE", "Team shape such as .x2 or 2x_x5"},
	{"workflow", "NAME", "Workflow, same as the word after the shape"},
	{"lang", "NAME", "Project language"},
	{"mode", "MODE", "Review mode"},
	{"model", "[ROLE=]ID", "Model for all roles or one role"},
	{"effort", "[ROLE=]LEVEL", "Reasoning effort for all roles or one role"},
	{"counts", "each|total", "Whether agent counts are per lead or in all"},
	{"agents", "N", "Total delegates"},
	{"phases", "LIST", "Phases to run, such as review,fix,integrate"},
	{"repairs", "N", "Repair rounds"},
	{"max-parallel", "N", "Sessions at once"},
	{"format", "FORMAT", "compact, table (or text), json, markdown (or md), prompt; plain is the old name of prompt"},
	{"check", "COMMAND", "Acceptance check; repeat for several"},
	{"goal", "", "Use the project goal as the task"},
	{"input-tokens", "N", "Input tokens per session, for a cost estimate"},
	{"output-tokens", "N", "Output tokens per session, for a cost estimate"},
	{"max-cost", "USD", "Refuse a plan projected to cost more"},
	{"research", "ID", "Attach a research brief; latest picks the newest"},
}, inventoryFlags, jsonFlag)

func legacy(handler func(ctx context.Context, a app) error) func(context.Context, *env, options) error {
	return func(ctx context.Context, e *env, o options) error {
		a, err := e.app(o)
		if err != nil {
			return err
		}
		return handler(ctx, a)
	}
}

var planCommand = command{
	hasJob: true,
	name:   "plan", category: categoryWork, gate: gateName,
	summary: "Plan a team and print it.",
	usage:   "[SHAPE] [WORKFLOW] [--agents N | --counts each|total] [--model [ROLE=]ID] [--effort [ROLE=]LEVEL] [--format FORMAT] -- TASK",
	flags: flags(planFlags, dryRunFlag, []flagSpec{
		{"existing-session", "", "Plan for the current thread"},
		{"session-model", "ID", "Model of the current thread"},
		{"session-effort", "LEVEL", "Effort of the current thread"},
	}),
	run: legacy(func(ctx context.Context, a app) error { return a.plan(ctx, "plan") }),
}

var expandRow = command{
	hasJob: true,
	name:   "expand", category: categoryWork, gate: gateName,
	summary: "Export a host-ready prompt for a team.",
	usage:   "[SHAPE] [WORKFLOW] [--existing-session] [--session-model ID] -- TASK",
	flags: flags(planFlags, []flagSpec{
		{"existing-session", "", "Plan for the current thread"},
		{"session-model", "ID", "Model of the current thread"},
		{"session-effort", "LEVEL", "Effort of the current thread"},
	}),
	run: legacy(func(ctx context.Context, a app) error { return a.plan(ctx, "expand") }),
}

var runCommand = command{
	hasJob: true,
	name:   "run", category: categoryWork, gate: gateName,
	summary: "Run a team and save a candidate patch.",
	usage:   "[SHAPE] [WORKFLOW] [--dry-run] [--read-only] [--accept-findings] [--timeout 10m] -- TASK",
	flags: flags(planFlags, dryRunFlag, []flagSpec{
		{"timeout", "DURATION", "Stop the run after this long (default 30m)"},
		{"read-only", "", "Do not let any session write"},
		{"accept-findings", "", "Accept review findings without a repair round"},
	}),
	run: legacy(func(ctx context.Context, a app) error { return a.plan(ctx, "run") }),
}

var resumeCommand = command{
	name: "resume", category: categoryWork, gate: gateName,
	summary: "Continue a saved run.", usage: "RUN [--accept-findings] [--timeout 10m]",
	flags: []flagSpec{{"timeout", "DURATION", "Stop after this long"}, {"accept-findings", "", "Accept review findings"}},
	run:   legacy(func(ctx context.Context, a app) error { return a.stateCommand(ctx, "resume") }),
}

var applyCommand = command{
	name: "apply", category: categoryWork, gate: gateName,
	summary: "Stage the patch of a completed run.", usage: "RUN",
	run: legacy(func(ctx context.Context, a app) error { return a.stateCommand(ctx, "apply") }),
}

var historyCommand = command{
	name: "history", category: categoryWork, defaultWord: "list",
	subs:    []string{"context", "list", "show"},
	summary: "List saved runs and their context.", usage: "list [--json] | show RUN | context RUN [SESSION KIND]",
	flags:  jsonFlag,
	noJSON: func(words []string) bool { return words[0] == "context" },
	run:    legacy(func(ctx context.Context, a app) error { return a.stateCommand(ctx, "history") }),
}

var evalCommand = command{
	name: "eval", category: categoryWork, gate: gateName,
	summary: "Compare two runs.", usage: "RUN-A RUN-B",
	run: legacy(func(ctx context.Context, a app) error { return a.stateCommand(ctx, "eval") }),
}

var goalCommand = command{
	name: "goal", category: categoryWork, defaultWord: "status",
	subs:    []string{"set", "update", "evidence", "handoff", "status"},
	summary: "Keep the project goal, its checks and evidence.", usage: "set OUTCOME [--check COMMAND] | update [OUTCOME] [--check COMMAND | --clear-checks] | evidence [--check COMMAND] TEXT | status [--json] | handoff [--json]",
	flags: flags(jsonFlag, []flagSpec{
		{"check", "COMMAND", "Acceptance check; repeat for several"},
		{"clear-checks", "", "Remove all checks when updating the goal"},
	}),
	noJSON: func(words []string) bool { return len(words) > 0 && words[0] != "status" && words[0] != "handoff" },
	run:    legacy(func(ctx context.Context, a app) error { return a.goal(ctx) }),
}

var migrateCommand = command{
	name: "migrate", category: categoryWork,
	subs:    []string{"apply", "plan", "restore"},
	summary: "Archive run context when the model changes.", usage: "plan|apply [--host NAME] [--role ROLE] [--model ID] [--id RUN] [--force] | restore SNAPSHOT",
	flags: []flagSpec{
		{"role", "ROLE", "Only this role"}, {"model", "ID", "Only this model"}, {"id", "RUN", "Only this run"},
		{"on", "model-change", "Select contexts whose role now resolves to another model"},
		{"provider", "NAME", "Only this provider"}, {"action", "NAME", "archive, summarize or reset-to-default"},
		{"kind", "KIND", "Only this artifact kind"}, {"session", "ID", "Only this session"},
		{"force", "", "Also archive a run still marked running, which a crashed ax leaves behind"},
	},
	run: legacy(func(ctx context.Context, a app) error { return a.stateCommand(ctx, "migrate") }),
}

var benchCommand = command{
	name: "bench", category: categoryWork, gate: gateName,
	summary: "Measure how long ax takes.", usage: "[--samples N]",
	raw: func([]string) bool { return true },
	run: func(ctx context.Context, e *env, o options) error { return e.bench(ctx, o) },
}

var researchCommand = command{
	name: "research", category: categoryResearch, defaultWord: "search", leadingDefault: true,
	subs:    []string{"search", "follow", "find", "read", "note", "show", "list", "sources"},
	summary: "Search Wikipedia, papers and public sources into a brief.",
	usage:   "[search] [--source NAME|GROUP|general|all] [--limit N] [--agents N] [--format markdown|latex|json] -- QUESTION\n  ax research follow ID | find ID -- TERMS | read ID N [--match PHRASE] | note ID -- TEXT | show ID | list | sources",
	flags: []flagSpec{
		{"extract", "", "Save a passage from the top result"}, {"query", "TERMS", "Public search terms, apart from the question"},
		{"source", "NAME", "Source name, group (reference, papers, code, packages, standards, docs, web, news, discussion, government, data), general or all"}, {"since", "YYYY-MM-DD", "Earliest date"},
		{"until", "YYYY-MM-DD", "Latest date"}, {"limit", "N", "Results to keep"}, {"format", "FORMAT", "markdown, latex or json"},
		{"cite", "N|URL", "Source to cite in a note; repeat"}, {"kind", "KIND", "Note kind: context, finding, decision, next, gap"},
		{"match", "PHRASE", "Show the part of a source around this phrase"}, {"agents", "N", "Run a team of N researchers"},
		{"model", "[ROLE=]ID", "Model for the research team"}, {"effort", "[ROLE=]LEVEL", "Effort for the research team"},
		{"max-parallel", "N", "Researchers at once"}, {"json", "", "Write JSON"},
	},
	run: legacy(func(ctx context.Context, a app) error { return a.research(ctx) }),
}

var modelsCommand = command{
	name: "models", category: categoryModels, defaultWord: "matrix",
	subs:    []string{"alias", "cost", "ladder", "list", "matrix", "prices", "recommend", "refresh", "scores", "suggest"},
	summary: "Show the model matrix, evidence, prices and inventories.",
	usage:   "matrix [--ids] [--explain] [--json] | alias NAME SELECTOR | list [--provider NAME] | refresh --endpoint URL --account SCOPE | refresh --evidence prices|scores [OPTIONS] | scores|ladder|prices|cost|recommend [OPTIONS] | suggest [OPTIONS] -- TASK",
	flags: flags([]flagSpec{
		{"ids", "", "Show model ids"}, {"explain", "", "Show where each choice comes from"},
		{"format", "FORMAT", "text, markdown or json"}, {"token-env", "NAME", "Variable holding the inventory token"},
	}, userFlag, inventoryFlags, jsonFlag),
	raw: func(args []string) bool {
		_, _, refreshing := evidenceRefreshArgs(modelWords(args))
		return evidenceWord(args) != "" || refreshing
	},
	run: modelsRun,
}

var configCommand = command{
	gateExempt: func(words []string) bool {
		return len(words) > 0 && slices.Contains([]string{"path", "set", "unset"}, words[0])
	},
	name: "config", category: categorySettings, gate: gateNone, defaultWord: "show",
	subs:    []string{"get", "keys", "path", "set", "show", "unset"},
	summary: "Read and change settings.", usage: "keys | get KEY | show [--explain] | path | unset KEY | set KEY VALUE [--user] [--profile NAME]",
	noJSON: func(words []string) bool { return len(words) > 0 && words[0] == "path" },
	flags:  flags(userFlag, jsonFlag, []flagSpec{{"explain", "", "Show where each value comes from"}, {"workflow", "NAME", "Scope the setting to a workflow"}}),
	run:    legacy(func(ctx context.Context, a app) error { return a.settings(ctx, "config") }),
}

var enableCommand = command{
	name: "enable", category: categorySettings, gate: gateNone,
	summary: "Turn a feature on.", usage: "FEATURE [--user] [--workflow NAME]",
	flags: flags(userFlag, []flagSpec{{"workflow", "NAME", "Scope to a workflow"}}),
	run:   legacy(func(ctx context.Context, a app) error { return a.settings(ctx, "enable") }),
}

var disableCommand = command{
	name: "disable", category: categorySettings, gate: gateNone,
	summary: "Turn a feature off.", usage: "FEATURE [--user] [--workflow NAME]",
	flags: flags(userFlag, []flagSpec{{"workflow", "NAME", "Scope to a workflow"}}),
	run:   legacy(func(ctx context.Context, a app) error { return a.settings(ctx, "disable") }),
}

var aliasRow = command{
	name: "alias", category: categorySettings, gate: gateName,
	summary: "Set a command abbreviation.", usage: "[--user] NAME COMMAND [ARG ...] | remove NAME [--user]",
	raw: func([]string) bool { return true },
	run: func(ctx context.Context, e *env, o options) error { return e.alias(ctx, o) },
}

var profileCommand = command{
	name: "profile", category: categorySettings, defaultWord: "show",
	subs:    []string{"list", "show"},
	summary: "List or show settings profiles.", usage: "list | show [--profile NAME]",
	noJSON: func(words []string) bool { return len(words) > 0 && words[0] == "path" },
	flags:  flags(userFlag, jsonFlag, []flagSpec{{"explain", "", "Show where each value comes from"}}),
	run:    legacy(func(ctx context.Context, a app) error { return a.settings(ctx, "profile") }),
}

var recipeCommand = command{
	name: "recipe", category: categoryWork, defaultWord: "list",
	subs:    []string{"list", "show"},
	summary: "List workflow recipes.", usage: "list | show NAME", flags: jsonFlag,
	run: legacy(func(ctx context.Context, a app) error { return a.recipe() }),
}

var promptCommand = command{
	name: "prompt", category: categorySettings, defaultWord: "list",
	subs:    []string{"diff", "list", "reset", "set", "show"},
	summary: "Show and override the instructions models receive.", usage: "list | show KEY | set KEY [--user] [--host NAME] -- TEXT | reset KEY [--user] | diff [KEY]",
	flags: flags(userFlag, jsonFlag),
	noJSON: func(words []string) bool {
		return len(words) > 0 && slices.Contains([]string{"set", "reset", "diff"}, words[0])
	},
	run: legacy(func(ctx context.Context, a app) error { return a.prompts() }),
}

var userCommand = command{
	name: "command", category: categorySettings, defaultWord: "list",
	subs: []string{"add", "list", "remove", "run", "show"}, flags: jsonFlag,
	summary: "Register your own executables as ax commands.", usage: "list | show NAME | add NAME -- EXECUTABLE [ARG ...] | run NAME [ARG ...] -- TASK | remove NAME",
	verbatim: func(words []string) bool { return len(words) >= 2 && words[0] == "run" },
	run:      legacy(func(ctx context.Context, a app) error { return a.command(ctx) }),
}

var featuresCommand = command{
	name: "features", category: categorySettings, gate: gateName,
	summary: "List every feature switch and whether it is on.", usage: "[--host NAME] [--json]", flags: jsonFlag,
	run: legacy(func(ctx context.Context, a app) error { return a.features() }),
}

var pathsCommand = command{
	name: "paths", category: categorySystem, gate: gateName,
	summary: "Show where ax keeps its files.", usage: "[--json]", flags: jsonFlag,
	run: legacy(func(ctx context.Context, a app) error { return a.paths() }),
}

var langCommand = command{
	name: "lang", category: categoryWork, defaultWord: "list",
	subs:    []string{"detect", "list", "register", "show"},
	summary: "List, detect and register project languages.", usage: "list | show NAME | detect [--lang NAME] | register FILE",
	flags: flags(jsonFlag, []flagSpec{{"lang", "NAME", "Language to use"}}),
	run:   legacy(func(ctx context.Context, a app) error { return a.language(ctx) }),
}

var agentsCommand = command{
	name: "agents", category: categoryWork,
	subs:    []string{"init"},
	summary: "Write project instructions for agents.", usage: "init [--lang NAME] [--rule TEXT] [--dry-run]",
	flags: flags(dryRunFlag, []flagSpec{{"lang", "NAME", "Language to use"}, {"rule", "TEXT", "Add a project rule; repeat"}}),
	run:   legacy(func(ctx context.Context, a app) error { return a.agents(ctx) }),
}

var harnessCommand = command{
	noTask: true,
	name:   "harness", category: categoryHarness, defaultWord: "list",
	subs:    []string{"list", "show", "native", "install", "remove"},
	summary: "List, inspect, install into and launch harnesses.", usage: "list | show [NAME] | native [NAME] -- [HOST_ARG ...] | install|remove [NAME ...]",
	flags: flags(dryRunFlag, jsonFlag), gateExempt: removing,
	noJSON: func(words []string) bool {
		return len(words) > 0 && slices.Contains([]string{"native", "install", "remove"}, words[0])
	},
	run: legacy(func(ctx context.Context, a app) error { return a.integration(ctx, "harness") }),
}

var skillCommand = command{
	noTask: true,
	name:   "skill", category: categoryHarness, defaultWord: "show",
	subs:    []string{"show", "install", "remove"},
	summary: "Show or install the ax skill.", usage: "show | install|remove NAME",
	flags: dryRunFlag, gateExempt: removing,
	run: legacy(func(ctx context.Context, a app) error { return a.integration(ctx, "skill") }),
}

var installCommand = command{
	noTask: true,
	name:   "install", category: categoryHarness, gate: gateNone,
	summary: "Install ax commands into detected harnesses.", usage: "[auto|all|HOST ...]",
	flags: dryRunFlag,
	run:   legacy(func(ctx context.Context, a app) error { return a.integration(ctx, "install") }),
}

var uninstallCommand = command{
	noTask:     true,
	gateExempt: func([]string) bool { return true },
	name:       "uninstall", category: categoryHarness, gate: gateNone,
	summary: "Remove integrations; with no harness named, all of ax's files.", usage: "[all|HOST ...] [--keep-config] [--delete-backups] [--delete-accounts]",
	flags: flags(dryRunFlag, uninstallFlags),
	run:   legacy(func(ctx context.Context, a app) error { return a.integration(ctx, "uninstall") }),
}

var doctorCommand = command{
	name: "doctor", category: categoryHarness, gate: gateName,
	summary: "Check which harnesses are present and integrated.", usage: "[HOST ...] [--json]", flags: jsonFlag,
	run: legacy(func(ctx context.Context, a app) error { return a.integration(ctx, "doctor") }),
}

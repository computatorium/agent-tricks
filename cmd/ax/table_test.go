package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/dirs"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

func TestTableRowsAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range allCommands() {
		if seen[c.name] {
			t.Errorf("%s appears twice", c.name)
		}
		seen[c.name] = true
		if c.run == nil || c.summary == "" || !slices.Contains(categories, c.category) {
			t.Errorf("%s needs run, summary and a known category", c.name)
		}
		flagNames := map[string]bool{}
		for _, spec := range c.flags {
			if spec.summary == "" || flagNames[spec.name] || isShared(spec.name) {
				t.Errorf("%s --%s is undescribed, repeated or shadows a shared flag", c.name, spec.name)
			}
			flagNames[spec.name] = true
		}
	}
}

func TestHelpListsEveryCommandByCategory(t *testing.T) {
	call := testCLI(t)
	text := commandOutput(t, call, "help")
	last := -1
	for _, group := range categories {
		at := strings.Index(text, "\n"+string(group)+"\n")
		if at < 0 || at < last {
			t.Fatalf("category %s missing or out of order in:\n%s", group, text)
		}
		last = at
	}
	for _, c := range allCommands() {
		if !strings.Contains(text, "\n"+c.name+" ") || !strings.Contains(text, c.summary) {
			t.Errorf("help omits %s", c.name)
		}
	}
	var entries []helpEntry
	if err := json.Unmarshal([]byte(commandOutput(t, call, "help", "--json")), &entries); err != nil || len(entries) != len(allCommands()) {
		t.Fatalf("help --json: %v, %d entries", err, len(entries))
	}
	for _, entry := range entries {
		if entry.Category == "" || entry.Usage == "" && entry.Name != "version" {
			t.Errorf("help --json entry %+v lacks category or usage", entry)
		}
	}
}

func TestCommandHelpShowsFlagsFromTheTable(t *testing.T) {
	call := testCLI(t)
	text := commandOutput(t, call, "help", "run")
	for _, want := range []string{"ax run ", "--timeout DURATION", "--read-only", "--model [ROLE=]ID", "--host NAME"} {
		if !strings.Contains(text, want) {
			t.Errorf("help run lacks %q:\n%s", want, text)
		}
	}
}

func TestFeaturesListTableCommands(t *testing.T) {
	call := testCLI(t)
	var features map[string]bool
	if err := json.Unmarshal([]byte(commandOutput(t, call, "features", "--json")), &features); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plan", "usage", "awake", "notify", "reset", "hook", "dash", "harness.remove", "skill.remove", "history.context", "research.sources", "models.matrix"} {
		if _, ok := features[name]; !ok {
			t.Errorf("features omits %s", name)
		}
	}
	for _, name := range []string{"config", "install", "enable", "help"} {
		if _, ok := features[name]; ok {
			t.Errorf("features lists %s, which cannot be switched off", name)
		}
	}
}

func TestUnknownNamesSuggestTheNearest(t *testing.T) {
	call := testCLI(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"pln", "--", "task"}, "hint: ax plan is the nearest name"},
		{[]string{"reserch", "topic"}, "hint: ax research is the nearest name"},
		{[]string{"plan", "--mdoe", "x"}, "hint: --mode is the nearest option"},
		{[]string{"disable", "reserch"}, "hint: research is the nearest"},
		{[]string{"zzzzzz"}, "hint: ax help"},
	} {
		if _, err := call(c.args...); err == nil || !strings.Contains(said(err), c.want) {
			t.Errorf("%v: got %v, want %q", c.args, err, c.want)
		}
	}
}

func TestDisableRejectsNamesThatSwitchNothing(t *testing.T) {
	call := testCLI(t)
	for _, name := range []string{"reserch", "config", "enable", "uninstall", "models.nothing"} {
		if _, err := call("disable", name); err == nil {
			t.Errorf("disable %s was accepted", name)
		}
	}
	for _, name := range []string{"research", "models.matrix", "harness.codex.native", "workflow.one-shot", "role.builder", "usage"} {
		if _, err := call("disable", name); err != nil {
			t.Errorf("disable %s: %v", name, err)
		}
	}
}

func TestAliasesResolveToTableCommands(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "alias", "ft", "features")
	commandOutput(t, call, "alias", "where", "paths", "--json")
	if out := commandOutput(t, call, "ft", "--json"); !strings.Contains(out, `"plan": true`) {
		t.Fatalf("alias to features: %s", out)
	}
	if out := commandOutput(t, call, "where"); !strings.Contains(out, "settings.user") {
		t.Fatalf("alias to paths: %s", out)
	}
	for _, bad := range [][]string{{"alias", "bad", "nosuchcommand"}, {"alias", "plan", "features"}, {"alias", "loop", "loop"}} {
		if _, err := call(bad...); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if _, err := call("alias", "remove", "ghost"); err == nil || !strings.Contains(said(err), "ghost") {
		t.Errorf("removing a missing alias: %v", err)
	}
}

func TestAliasKeepsHostAndRejectsNothingElse(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "alias", "rv", "expand", ".x2", "review", "--host", "codex")
	var argv []string
	out := commandOutput(t, call, "alias", "resolve", "--default-host", "pi", "--", "rv", "--", "task")
	if err := json.Unmarshal([]byte(out), &argv); err != nil || !slices.Contains(argv, "--host") || !slices.Contains(argv, "codex") {
		t.Fatalf("host dropped from alias: %v %v", argv, err)
	}
	// --user is a flag only before the target; later it belongs to the target.
	commandOutput(t, call, "alias", "keep", "plan", "_", "--user")
	if got := commandOutput(t, call, "alias"); !strings.Contains(got, `--user\"]`) {
		t.Fatalf("--user argument was removed: %s", got)
	}
}

func TestEveryShorthandFormPlans(t *testing.T) {
	call := testCLI(t)
	for _, shape := range []string{"_", ".x2", ".X2", "2x5", "2X5", "2x_x5", " 2x5 ", "1x3", ".x1"} {
		out, err := call("plan", shape, "review", "--json", "--", "task")
		if err != nil {
			t.Errorf("plan %q: %v", shape, err)
			continue
		}
		var p core.Plan
		if err := json.Unmarshal([]byte(out), &p); err != nil || p.Task != "task" {
			t.Errorf("plan %q: %v %s", shape, err, out)
		}
		// The bare form works without the word plan.
		if _, err := call(shape, "review", "--json", "--", "task"); err != nil {
			t.Errorf("bare %q: %v", shape, err)
		}
	}
	for _, shape := range []string{"2x5x1x1", "2.5x1"} {
		if _, err := call(shape, "review", "--", "task"); err == nil || !strings.Contains(said(err), "valid shapes") {
			t.Errorf("%q: error does not show a valid example: %v", shape, err)
		}
	}
}

func TestResumeUsesTheSameGatesAsRun(t *testing.T) {
	call := testCLI(t)
	plan, err := json.Marshal(core.Plan{Workflow: "build"})
	if err != nil {
		t.Fatal(err)
	}
	seedTestStore(t, recordState("r1", "stopped", "codex", plan))
	commandOutput(t, call, "disable", "harness.codex.run")
	if _, err := call("resume", "r1"); err == nil || !strings.Contains(said(err), "harness.codex.run is disabled") {
		t.Fatalf("resume bypassed the host switch: %v", err)
	}
}

func TestVerboseFlagsAreJSONOrRejected(t *testing.T) {
	call := testCLI(t)
	var profiles []string
	if err := json.Unmarshal([]byte(commandOutput(t, call, "profile", "list", "--json")), &profiles); err != nil {
		t.Fatalf("profile list --json: %v", err)
	}
	if err := json.Unmarshal([]byte(commandOutput(t, call, "command", "list", "--json")), &profiles); err != nil {
		t.Fatalf("command list --json: %v", err)
	}
	for _, args := range [][]string{{"install", "--json"}, {"uninstall", "--json"}, {"skill", "show", "--json"}} {
		if _, err := call(args...); err == nil || !strings.Contains(said(err), "unknown option --json for ax") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if out := commandOutput(t, call, "models", "--json", "scores", "--help"); !strings.Contains(out, "ax models scores") {
		t.Errorf("models --json scores --help: %s", out)
	}
}

func TestOutputSettingsApply(t *testing.T) {
	isolate(t)
	for _, c := range []struct {
		options      map[string]string
		color, ascii bool
	}{
		{map[string]string{"output.mode": "rich"}, true, false},
		{map[string]string{"output.mode": "rich", "output.color": "off", "output.unicode": "off"}, false, true},
		{map[string]string{"output.mode": "plain"}, false, true},
	} {
		var out bytes.Buffer
		e, err := newEnv(nil, &out, &out)
		if err != nil {
			t.Fatal(err)
		}
		e.cfg = &settings.Config{Options: c.options}
		e.applyOutput()
		e.ui.Status(ui.StateOK, "x")
		got := out.String()
		if has := strings.Contains(got, "\x1b["); has != c.color {
			t.Errorf("%v: color = %t in %q", c.options, has, got)
		}
		if plain := strings.Contains(got, "ok"); plain != c.ascii {
			t.Errorf("%v: ASCII label = %t in %q", c.options, plain, got)
		}
	}
	var out bytes.Buffer
	e, _ := newEnv(nil, &out, &out)
	e.cfg = &settings.Config{Options: map[string]string{"output.mode": "json"}}
	e.applyOutput()
	if !e.ui.Caps().JSON {
		t.Error("output.mode=json did not select JSON")
	}
}

func TestOutputModeJSONTurnsOnJSONFlags(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "config", "set", "output.mode", "json", "--user")
	var features map[string]bool
	if err := json.Unmarshal([]byte(commandOutput(t, call, "features")), &features); err != nil {
		t.Fatalf("output.mode=json did not give JSON: %v", err)
	}
}

func TestHelpIsFast(t *testing.T) {
	call := testCLI(t)
	var took []time.Duration
	for range 11 {
		start := time.Now()
		commandOutput(t, call, "help")
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	if median := took[len(took)/2]; median > 20*time.Millisecond {
		t.Errorf("median ax help took %v, want under 20ms", median)
	}
}

func TestNativePassthroughExitStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the harness")
	}
	call := testCLI(t)
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"args: $*\"\nexit 3\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := call("harness", "native", "codex", "--", "--version")
	var exit nativeExit
	if !errors.As(err, &exit) || exit.code != 3 || !strings.Contains(out, "--version") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestFormatsAreEnums(t *testing.T) {
	call := testCLI(t)
	if _, err := call("models", "matrix", "--format", "mardown"); err == nil || !strings.Contains(said(err), "text, markdown, json") {
		t.Errorf("misspelt matrix format: %v", err)
	}
	if out := commandOutput(t, call, "models", "matrix", "--format", " Markdown "); !strings.Contains(out, "|") {
		t.Errorf("markdown matrix: %s", out)
	}
	if _, err := call("research", "list", "--format", "docx"); err == nil || !strings.Contains(said(err), "markdown, md, latex, tex, json") {
		t.Errorf("unknown research format: %v", err)
	}
	if out := commandOutput(t, call, "research", "list", "--format", "JSON"); !json.Valid([]byte(out)) {
		t.Errorf("uppercase JSON format: %s", out)
	}
}

func TestHookRunSwallowsSetupErrors(t *testing.T) {
	call := testCLI(t)
	out, err := call("--project", filepath.Join(t.TempDir(), "missing"), "hook", "run", "stop")
	if err != nil || out != "" {
		t.Errorf("hook run with a bad project: out %q err %v", out, err)
	}
}

func TestUninstallAllClearsAxState(t *testing.T) {
	call := testCLI(t)
	root, err := dirs.State()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "awake", "awake.json"), "{}")
	writeTestFile(t, filepath.Join(root, "reset", "reset.lock"), "")
	commandOutput(t, call, "uninstall")
	for _, name := range []string{"awake", "reset"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Errorf("%s state survived uninstall: %v", name, err)
		}
	}
}

func TestConfigKeysAreGroupedAndShowListsEntries(t *testing.T) {
	call := testCLI(t)
	keys := commandOutput(t, call, "config", "keys")
	if !strings.Contains(keys, "Output\n") || !strings.Contains(keys, "output.mode") {
		t.Errorf("config keys not grouped: %s", keys)
	}
	if show := commandOutput(t, call, "config", "show", "--explain"); !strings.Contains(show, "output.mode") {
		t.Errorf("config show: %s", show)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/dirs"
)

func TestPlanAbbreviationPreservesArguments(t *testing.T) {
	dir := t.TempDir()
	isolate(t)
	args := []string{"alias", "rr", "plan", ".x2", "review", "--mode", "adversarial", "--project", dir}
	var output bytes.Buffer
	if err := runCLI(t.Context(), args, &output, &output); err != nil {
		t.Fatal(err)
	}
	task := "file $HOME; keep --json\nand spaces"
	if err := runCLI(t.Context(), []string{"rr", "--project", dir, "--json", "--", task}, &output, &output); err != nil {
		t.Fatal(err)
	}
	var plan core.Plan
	if e := json.Unmarshal(output.Bytes(), &plan); e != nil {
		t.Fatal(e)
	}
	if plan.Mode != "adversarial" || plan.Task != task || plan.Delegated != 2 {
		t.Fatal(plan)
	}
}
func TestDryRunStartsNoProcessOrInstall(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	state := filepath.Join(dir, "unused")
	isolate(t)
	t.Setenv("AX_STATE_DIR", state)
	t.Setenv("CODEX_HOME", home)
	for _, args := range [][]string{{"run", "_", "build", "--dry-run", "--", "task"}, {"install", "--host", "codex", "--dry-run"}, {"uninstall", "--host", "codex", "--dry-run"}} {
		var b bytes.Buffer
		if e := runCLI(t.Context(), args, &b, &b); e != nil {
			t.Fatal(args, e)
		}
		if b.Len() == 0 {
			t.Fatal("empty preview")
		}
	}
	if _, e := os.Stat(state); !os.IsNotExist(e) {
		t.Fatal("dry run created state", e)
	}
	files, e := os.ReadDir(home)
	if e != nil || len(files) != 0 {
		t.Fatal(files, e)
	}
}
func TestMalformedShapeAndMissingFlagValue(t *testing.T) {
	isolate(t)
	for _, args := range [][]string{{"p", "2x5x1x1", "--", "inspect"}, {"plan", "_", "--lang", "--json"}} {
		var b bytes.Buffer
		if e := runCLI(t.Context(), args, &b, &b); e == nil {
			t.Fatalf("%v unexpectedly produced %s", args, b.String())
		}
	}
}
func TestHelpThroughAlias(t *testing.T) {
	isolate(t)
	for _, args := range [][]string{{"p", "--help"}, {"plan", "_", "build", "--help"}, {"help", "models", "cost"}} {
		var b bytes.Buffer
		if e := runCLI(t.Context(), args, &b, &b); e != nil || !strings.Contains(b.String(), "ax ") {
			t.Fatal(args, b.String(), e)
		}
	}
}

func TestDisabledFeatureAppliesToEquivalentCommands(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	isolate(t)
	var out bytes.Buffer
	for _, feature := range []string{"workflow.oneshot", "models.matrix", "prompt.list"} {
		if err := runCLI(t.Context(), []string{"disable", feature}, &out, &out); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"plan", "_", "oneshot", "--", "task"}, {"expand", "_", "one-shot", "--", "task"},
		{"models"}, {"models", "matrix"}, {"prompt"}, {"prompt", "list"},
	} {
		if err := runCLI(t.Context(), args, &out, &out); err == nil || !strings.Contains(said(err), "disabled") {
			t.Errorf("%v: expected disabled feature, got %v", args, err)
		}
	}
	if err := runCLI(t.Context(), []string{"enable", "workflow.one-shot"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t.Context(), []string{"plan", "_", "oneshot", "--", "task"}, &out, &out); err != nil {
		t.Fatal(err)
	}
}

func TestModelInventorySettings(t *testing.T) {
	t.Chdir(t.TempDir())
	isolate(t)
	var out bytes.Buffer
	call := func(words ...string) error { out.Reset(); return runCLI(t.Context(), words, &out, &out) }
	if err := call("models", "list", "--provider", "openai"); err != nil || !strings.Contains(out.String(), "gpt-6.2-sol") {
		t.Fatalf("offline list: %v %s", err, &out)
	}
	for key, value := range map[string]string{"inventory.endpoint": "https://example.invalid/v1", "inventory.account": "lab", "inventory.api": "openai"} {
		if err := call("config", "set", key, value); err != nil {
			t.Fatal(err)
		}
		if err := call("config", "get", key); err != nil || !strings.Contains(out.String(), value) {
			t.Fatalf("%s: %v %s", key, err, &out)
		}
	}
	if err := call("models", "refresh", "--token-env", "AX_TEST_TOKEN"); err == nil || !strings.Contains(said(err), "hint: --endpoint URL --token-env NAME") {
		t.Fatalf("implicit credential destination: %v", err)
	}
}

func TestRecipeJSON(t *testing.T) {
	call := testCLI(t)
	var recipes []struct{ Name, Direction string }
	if err := json.Unmarshal([]byte(commandOutput(t, call, "recipe", "list", "--json")), &recipes); err != nil {
		t.Fatal(err)
	}
	if len(recipes) == 0 || recipes[0].Name == "" || recipes[0].Direction == "" {
		t.Fatalf("invalid recipes: %v", recipes)
	}
	var recipe struct{ Name, Direction string }
	if err := json.Unmarshal([]byte(commandOutput(t, call, "recipe", "show", recipes[0].Name, "--json")), &recipe); err != nil || recipe != recipes[0] {
		t.Fatalf("recipe show = %v, %v; want %v", recipe, err, recipes[0])
	}
}

func TestFeatureToggleRejectsAmbiguousScope(t *testing.T) {
	call := testCLI(t)
	for _, cmd := range []string{"enable", "disable"} {
		if _, err := call(cmd, "plan", "--workflow", "build", "--host", "codex"); err == nil {
			t.Errorf("%s accepted both host and workflow scopes", cmd)
		}
	}
}

// ax paths answers from internal/dirs, the package everything that writes
// asks, so what it prints is where the files are.
func TestPathsReportsEveryDirectoryAxKeeps(t *testing.T) {
	call := testCLI(t)
	var paths []struct{ Feature, Path string }
	if err := json.Unmarshal([]byte(commandOutput(t, call, "paths", "--json")), &paths); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, path := range paths {
		got[path.Feature] = path.Path
	}
	for feature, area := range map[string]string{"state.awake": dirs.Awake, "state.hook": dirs.Hook, "state.reset": dirs.Reset, "state.install": dirs.Integrations} {
		if want, _ := dirs.StateOf(area); got[feature] != want || want == "" {
			t.Errorf("%s = %q, want %q", feature, got[feature], want)
		}
	}
	for feature, area := range map[string]string{"cache.research": dirs.Research, "cache.evidence": dirs.Evidence, "cache.usage": dirs.Usage} {
		if want, _ := dirs.CacheOf(area); got[feature] != want || want == "" {
			t.Errorf("%s = %q, want %q", feature, got[feature], want)
		}
	}
	if want, _ := dirs.UserSettings(); got["settings.user"] != want {
		t.Errorf("settings.user = %q, want %q", got["settings.user"], want)
	}
}

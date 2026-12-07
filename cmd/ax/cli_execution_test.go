package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/filelock"
	"agenttricks/internal/record"
)

func TestLeadingSharedOptions(t *testing.T) {
	call := testCLI(t)
	project := filepath.Join(t.TempDir(), "project with spaces")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	const profile = "review"
	const task = "Preserve \"quoted\" text and $HOME\n--project literal"
	commandOutput(t, call, "--project", project, "--profile="+profile, "config", "set", "max_parallel", "9")
	prefix := []string{"--project", project, "--profile=" + profile, "--host", "codex"}
	leadArgs := append(append([]string{}, prefix...), "plan", "_", "--json", "--", task)
	afterArgs := []string{"plan", "_", "--project=" + project, "--profile", profile, "--host=codex", "--json", "--", task}
	want := commandOutput(t, call, afterArgs...)
	if got := commandOutput(t, call, leadArgs...); got != want {
		t.Fatalf("leading and command-first options differ: %s", got)
	}
	var plan core.Plan
	if err := json.Unmarshal([]byte(want), &plan); err != nil || plan.Task != task || plan.MaxParallel != 9 || plan.Profile != profile {
		t.Fatalf("selected context or literal task changed: %s (%v)", want, err)
	}
	repeated := append(append([]string{"--project", "missing"}, prefix...), "plan", "_", "--json", "--", task)
	if got := commandOutput(t, call, repeated...); got != want {
		t.Fatalf("later shared options did not override earlier ones: %s", got)
	}

	commandOutput(t, call, "--project", project, "--profile", profile, "alias", "fixed", "--", "plan", "_", "--json", "--", task)
	commandOutput(t, call, "alias", "--project", project, "--profile", profile, "linked", "--", "fixed")
	commandOutput(t, call, "alias", "--project", project, "--profile", profile, "prescoped", "--", "--host=codex", "fixed")
	if got := commandOutput(t, call, append(append([]string{}, prefix...), "prescoped")...); got != want {
		t.Fatalf("prefix inside an alias was lost: %s", got)
	}
	got := commandOutput(t, call, append(append([]string{}, prefix...), "linked")...)
	if got != want {
		t.Fatalf("scope changed across chained aliases with a fixed task: %s", got)
	}
	if got := commandOutput(t, call, append([]string{"linked"}, prefix...)...); got != want {
		t.Fatalf("command-first alias scope became part of its fixed task: %s", got)
	}
	shorthand := append(append([]string{}, prefix...), "_", "--json", "--", task)
	if got := commandOutput(t, call, shorthand...); got != want {
		t.Fatalf("scope changed through positional shorthand: %s", got)
	}
	machine := append([]string{"alias", "resolve", "--default-host", "codex", "--"}, prefix...)
	raw := commandOutput(t, call, append(machine, "linked")...)
	var expanded []string
	if err := json.Unmarshal([]byte(raw), &expanded); err != nil || len(expanded) == 0 {
		t.Fatalf("machine alias resolver did not expand a prefixed alias: %q (%v)", raw, err)
	}
	if got := commandOutput(t, call, expanded...); got != want {
		t.Fatalf("machine alias resolver changed argv: %s", got)
	}
	if got := commandOutput(t, call, append(append([]string{}, prefix...), "help", "linked")...); !strings.HasPrefix(got, "ax plan ") {
		t.Fatalf("prefixed help did not resolve alias: %s", got)
	}
	if got, err := call("--project", project, "--", "help"); err == nil || got != "" {
		t.Fatalf("command unexpectedly found past separator: %q (%v)", got, err)
	}
	if _, err := call("--project", "--host", "codex", "paths"); err == nil || !strings.Contains(said(err), "missing value for --project") || !strings.Contains(said(err), "hint: --project DIR") {
		t.Fatalf("missing shared option was not rejected: %v", err)
	}

	cat, err := exec.LookPath("cat")
	if err != nil {
		return
	}
	commandOutput(t, call, "command", "add", "echo-input", "--", cat)
	input := commandOutput(t, call, "--project", project, "command", "run", "echo-input", "--project", "extension-arg", "--", task)
	var extension extensionInput
	if err := json.Unmarshal([]byte(input), &extension); err != nil || extension.Project != project || extension.Task != task ||
		strings.Join(extension.Arguments, " ") != "--project extension-arg" {
		t.Fatalf("shared scope consumed extension argv: %s (%v)", input, err)
	}
}

func TestDryRunValidationAndJSON(t *testing.T) {
	call := testCLI(t)
	t.Setenv("PATH", t.TempDir())
	for _, dry := range [][]string{nil, {"--dry-run"}} {
		args := append([]string{"run", "_", "build"}, dry...)
		if _, err := call(args...); err == nil || !strings.Contains(said(err), "supply a task") {
			t.Fatalf("%v did not reject an empty task: %v", args, err)
		}
	}
	commandOutput(t, call, "disable", "--host", "codex", "harness.codex.run")
	for _, dry := range [][]string{nil, {"--dry-run"}} {
		args := append([]string{"run", "_", "build", "--host", "codex"}, dry...)
		args = append(args, "--", "test task")
		if _, err := call(args...); err == nil || !strings.Contains(said(err), "codex run is disabled") {
			t.Fatalf("%v bypassed the host run switch: %v", args, err)
		}
	}
	commandOutput(t, call, "enable", "--host", "codex", "harness.codex.run")
	commandOutput(t, call, "disable", "--host", "codex", "harness.codex.plan")
	raw := commandOutput(t, call, "run", "_", "--dry-run", "--json", "--", "test task")
	var plan core.Plan
	if err := json.Unmarshal([]byte(raw), &plan); err != nil || plan.Task != "test task" {
		t.Fatalf("valid dry run did not render a plan: %q (%v)", raw, err)
	}
	store, err := record.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.Dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry run touched state: %v", err)
	}
	if got := strings.TrimSpace(commandOutput(t, call, "history", "list", "--json")); got != "[]" {
		t.Fatalf("dry run created state or empty history was malformed: %q", got)
	}
	seedTestStore(t, record.State{Runs: []record.Run{{ID: "saved"}}})
	raw = commandOutput(t, call, "history", "list", "--json")
	var runs []record.Run
	if err := json.Unmarshal([]byte(raw), &runs); err != nil || len(runs) != 1 || runs[0].ID != "saved" {
		t.Fatalf("populated history was malformed: %q (%v)", raw, err)
	}
	for _, args := range [][]string{{"models", "matrix", "--json"}, {"models", "matrix", "--format", "json"}, {"models", "matrix", "--explain", "--json"}} {
		var table struct {
			Columns []string
			Rows    [][]string
		}
		raw := commandOutput(t, call, args...)
		if err := json.Unmarshal([]byte(raw), &table); err != nil || len(table.Rows) == 0 || len(table.Rows[0]) != len(table.Columns) {
			t.Fatalf("invalid matrix: %q (%v)", raw, err)
		}
	}
}

func TestExportCountsWaitingOwners(t *testing.T) {
	call := testCLI(t)
	for _, format := range []string{"prompt", "json"} {
		args := []string{"expand", "2x1", "build", "--format", format, "--existing-session", "--max-parallel"}
		if _, err := call(append(append([]string{}, args...), "3", "--", "update two fixtures")...); err == nil ||
			!strings.Contains(said(err), "hint: --max-parallel 4") {
			t.Fatalf("retained earlier owner was omitted in %s: %v", format, err)
		}
		commandOutput(t, call, append(args, "4", "--", "update two fixtures")...)
	}
	if _, err := call("plan", "2x1", "build", "--max-parallel", "3", "--format", "markdown"); err == nil {
		t.Fatal("prompt export through the plan command omitted its owner budget check")
	}
	commandOutput(t, call, "plan", "2x1", "build", "--max-parallel", "3", "--format", "table")
}

func TestManualModelChangeUsesLegacySelection(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "config", "set", "--host", "claude", "role.builder.model", "anthropic/sonnet")
	st := record.State{}
	for _, item := range []struct{ run, selection, reported string }{
		{"unchanged", "sonnet", "claude-sonnet-5-5"},
		{"changed", "opus", "claude-opus-old"},
	} {
		binding := record.Binding{Selection: catalog.Selection{ID: item.selection}, SentModel: item.selection, ReportedModel: item.reported}
		run := record.Run{ID: item.run, Host: "claude", Status: "completed", ModelsUsed: map[string]record.Binding{"root": binding}}
		st.Runs = append(st.Runs, run)
		artifacts := record.NewContext(run, "root", "builder", "anthropic", item.reported, "evidence", binding)
		for i := range artifacts {
			artifacts[i].Selection = ""
		}
		st.Contexts = append(st.Contexts, artifacts...)
	}
	store := seedTestStore(t, st)
	suffix := []string{"--host", "claude", "--role", "builder", "--on", "model-change"}
	preview := commandOutput(t, call, append([]string{"migrate", "plan"}, suffix...)...)
	if strings.Contains(preview, "unchanged") || !strings.Contains(preview, "2 matching session artifacts") {
		t.Fatalf("wrong legacy migration preview: %s", preview)
	}
	commandOutput(t, call, append([]string{"migrate", "apply"}, suffix...)...)
	result, err := store.Read()
	if err != nil || len(result.Contexts) != 2 || len(result.Archives) != 1 || len(result.Archives[0].Contexts) != 2 {
		t.Fatalf("wrong legacy migration result: %+v (%v)", result, err)
	}
	for _, c := range result.Contexts {
		if c.Run != "unchanged" {
			t.Fatalf("wrong artifact kept active: %+v", c)
		}
	}
	for _, c := range result.Archives[0].Contexts {
		if c.Run != "changed" {
			t.Fatalf("wrong artifact archived: %+v", c)
		}
	}
}

func TestGoalUpdatesCancelWhileContended(t *testing.T) {
	testCLI(t)
	store := seedTestStore(t, record.State{Goal: record.Goal{Outcome: "initial"}})
	path := filepath.Join(store.Dir, "state.json")
	before := readTestFile(t, path)
	for _, args := range [][]string{{"goal", "set", "changed"}, {"goal", "evidence", "changed"}} {
		t.Run(args[1], func(t *testing.T) {
			lock, err := filelock.Acquire(filepath.Join(store.Dir, "write.lock"))
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- runCLI(ctx, args, io.Discard, io.Discard) }()
			select {
			case err := <-done:
				t.Fatalf("goal writer never waited for the lock: %v", err)
			case <-time.After(75 * time.Millisecond):
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("goal writer returned %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("canceled goal writer remained blocked")
			}
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
			if got := readTestFile(t, path); got != before {
				t.Fatalf("canceled goal writer changed state: %s", got)
			}
		})
	}
}

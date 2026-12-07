package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/filelock"
	"agenttricks/internal/record"
	"agenttricks/internal/settings"
)

// isolate points every location ax reads at a temporary directory, so no test
// depends on or touches the real home, harness installs or git configuration.
func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	for _, name := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "CURSOR_CONFIG_DIR", "OPENCODE_CONFIG_DIR"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	t.Setenv("AX_STATE_DIR", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("NO_COLOR", "1")
	// No tool on the machine's PATH may answer for a harness or helper, and
	// the tests do not depend on the directory they were started from.
	t.Setenv("PATH", t.TempDir())
	t.Chdir(t.TempDir())
}

func testCLI(t *testing.T) func(...string) (string, error) {
	t.Helper()
	isolate(t)
	t.Chdir(t.TempDir())
	t.Setenv("AX_HOST", "codex")
	return func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runCLI(t.Context(), args, &out, io.Discard)
		return out.String(), err
	}
}

func commandOutput(t *testing.T, call func(...string) (string, error), args ...string) string {
	t.Helper()
	out, err := call(args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func seedTestStore(t *testing.T, st record.State) record.Store {
	t.Helper()
	s, err := record.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateContext(t.Context(), func(state *record.State) error {
		*state = st
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrationSelectorsAndTimeout(t *testing.T) {
	call := testCLI(t)
	s := seedTestStore(t, record.State{
		Runs: []record.Run{{ID: "r1", Status: "completed"}, {ID: "r2", Status: "completed"}},
		Contexts: []record.Context{
			{Run: "r1", Host: "codex", Role: "builder", Model: "old-model", Kind: "transcript", Text: "first"},
			{Run: "r2", Host: "codex", Role: "builder", Model: "old-model", Kind: "transcript", Text: "second"},
		},
	})
	commandOutput(t, call, "config", "set", "on_model_change.history", "archive-and-start-fresh")
	path := filepath.Join(s.Dir, "state.json")
	before := readTestFile(t, path)
	for _, args := range [][]string{
		{"migrate", "apply", "r1"},
		{"migrate", "apply", "--id="},
		{"migrate", "apply", "--role=  "},
		{"migrate", "apply", "--", "r1"},
		{"run", "_", "build", "--timeout", "0s", "--", "work"},
	} {
		if _, err := call(args...); err == nil {
			t.Errorf("accepted %v", args)
		}
		if got := readTestFile(t, path); got != before {
			t.Errorf("%v modified run state", args)
		}
	}
	commandOutput(t, call, "migrate", "apply", "--id", "r1")
	st, err := s.Read()
	if err != nil || len(st.Runs) != 1 || st.Runs[0].ID != "r2" || len(st.Contexts) != 1 || st.Contexts[0].Run != "r2" ||
		len(st.Archives) != 1 || len(st.Archives[0].Runs) != 1 || st.Archives[0].Runs[0].ID != "r1" ||
		len(st.Archives[0].Contexts) != 1 || st.Archives[0].Contexts[0].Run != "r1" {
		t.Fatalf("wrong migration selection: %+v, %v", st, err)
	}
}

func TestNativeSelectedHostGate(t *testing.T) {
	call := testCLI(t)
	t.Setenv("AX_HOST", "pi")
	commandOutput(t, call, "disable", "--host", "codex", "harness.codex.native")
	for _, args := range [][]string{
		{"harness", "native", "codex", "--", "--version"},
		{"harness", "native", "--host", "codex", "--", "--version"},
	} {
		if _, err := call(args...); err == nil || !strings.Contains(said(err), "harness.codex.native is disabled") {
			t.Fatalf("%v bypassed host setting: %v", args, err)
		}
	}
}

func TestAliasArgumentsAndMachineResolution(t *testing.T) {
	call := testCLI(t)
	for _, args := range [][]string{
		{"alias", "first", "plan", "_", "--", "literal", "--user"},
		{"alias", "second", "--", "plan", "_", "--", "literal", "--user"},
		{"alias", "x", "--", "plan", "_", "--", "literal", "--user"},
	} {
		commandOutput(t, call, args...)
	}
	user, err := settings.Path(".", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(user); !os.IsNotExist(err) {
		t.Fatalf("literal flag changed user settings: %v", err)
	}
	for _, name := range []string{"first", "second", "x"} {
		expanded := commandOutput(t, call, "alias", "resolve", "--default-host", "pi", "--", name)
		var argv []string
		if err := json.Unmarshal([]byte(expanded), &argv); err != nil || !slices.Equal(argv, []string{"plan", "_", "--", "literal", "--user"}) {
			t.Fatalf("alias %s: %q (%v)", name, expanded, err)
		}
		if got := commandOutput(t, call, name); !strings.Contains(got, "Task  literal --user") {
			t.Fatalf("alias %s lost the task flag: %s", name, got)
		}
	}
	commandOutput(t, call, "config", "set", "--host", "pi", "abbreviation.scoped", `["plan","_"]`)
	commandOutput(t, call, "disable", "--host", "pi", "alias")
	got := commandOutput(t, call, "alias", "resolve", "--default-host", "pi", "--", "scoped", "--", "quoted task")
	var argv []string
	if err := json.Unmarshal([]byte(got), &argv); err != nil || !slices.Equal(argv, []string{"plan", "_", "--", "quoted task"}) {
		t.Fatalf("host alias resolution: %s", got)
	}
	if got := commandOutput(t, call, "alias", "resolve", "--default-host", "pi", "--", "scoped", "--host", "codex", "--", "other host"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("shared host override was not honored: %s", got)
	}
}

func TestExtensionOptionsReachProcess(t *testing.T) {
	cat, err := exec.LookPath("cat")
	call := testCLI(t)
	if err != nil {
		t.Skip("cat is required as the echo fixture")
	}
	commandOutput(t, call, "command", "add", "echo-input", "--", cat)
	raw := commandOutput(t, call, "command", "run", "echo-input", "--verbose", "--help", "--", "weekly")
	var got extensionInput
	if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Task != "weekly" || !slices.Equal(got.Arguments, []string{"--verbose", "--help"}) {
		t.Fatalf("extension received %q (%v)", raw, err)
	}
}

func TestModelEvidenceLeadingSharedOptions(t *testing.T) {
	call := testCLI(t)
	before := commandOutput(t, call, "models", "--project", ".", "scores", "--json")
	after := commandOutput(t, call, "models", "scores", "--project", ".", "--json")
	if before != after || !json.Valid([]byte(before)) {
		t.Fatalf("different models evidence by shared option placement")
	}
}

func TestUninstallHelpAndTaskDoNotDispatch(t *testing.T) {
	call := testCLI(t)
	// Isolate the fixture even if a regression reaches the integration.
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "OPENCODE_CONFIG_DIR"} {
		t.Setenv(key, home)
	}
	t.Setenv("PATH", t.TempDir())
	for _, args := range [][]string{
		{"help", "uninstall", "--", "invalid-host"},
		{"uninstall", "invalid-host", "--help"},
		{"help", "harness", "remove", "--", "invalid-host"},
		{"help", "skill", "remove", "--", "invalid-host"},
	} {
		got := commandOutput(t, call, args...)
		if !strings.HasPrefix(got, "ax ") {
			t.Fatalf("%v produced no command help: %q", args, got)
		}
	}
	for _, args := range [][]string{
		{"uninstall", "--", "--help"},
		{"harness", "remove", "--", "--help"},
		{"skill", "remove", "--", "--help"},
	} {
		if _, err := call(args...); err == nil || !strings.Contains(said(err), "the arguments do not fit its syntax") || !strings.Contains(said(err), "\nhint: ax ") {
			t.Fatalf("%v reached integration dispatch: %v", args, err)
		}
	}
}

func TestMissingProjectAndNestedLanguageConfig(t *testing.T) {
	git := fixtureGit(t)
	call := testCLI(t)
	runTestGit(t, git, "init", "-q")
	commandOutput(t, call, "config", "set", "max_parallel", "8")
	commandOutput(t, call, "disable", "command")
	path := filepath.Join(".ax", "config.toml")
	before := readTestFile(t, path)
	if _, err := call("config", "set", "--project", "missing", "max_parallel", "2"); err == nil {
		t.Fatal("missing explicit project resolved to an ancestor")
	}
	if readTestFile(t, path) != before {
		t.Fatal("settings were changed")
	}
	writeTestFile(t, "spec.json", `{"name":"Sample","markers":["sample.yml"]}`)
	writeTestFile(t, filepath.Join("sub", "README"), "example")
	commandOutput(t, call, "lang", "register", "spec.json", "--project", "sub")
	if got := commandOutput(t, call, "config", "get", "max_parallel", "--project", "sub"); !strings.Contains(got, "max_parallel = 8") {
		t.Fatal(got)
	}
	if _, err := call("command", "list", "--project", "sub"); err == nil || !strings.Contains(said(err), "disabled") {
		t.Fatalf("registration dropped a feature switch: %v", err)
	}

	registry := filepath.Join("sub", ".ax", "languages.json")
	beforeRegistry := readTestFile(t, registry)
	writeTestFile(t, "spec.json", `{"name":"Second"} {}`)
	if _, err := call("lang", "register", "spec.json", "--project", "sub"); err == nil {
		t.Fatal("language registration accepted trailing JSON")
	}
	if readTestFile(t, registry) != beforeRegistry {
		t.Fatal("trailing JSON changed registry")
	}
}

func TestInterruptedSettingsWriter(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "config", "set", "max_parallel", "8")
	config := filepath.Join(".ax", "config.toml")
	before := readTestFile(t, config)
	lock, err := filelock.Acquire(filepath.Join(".ax", ".config.toml.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runCLI(ctx, []string{"config", "set", "max_parallel", "1"}, io.Discard, io.Discard)
	}()
	select {
	case err := <-done:
		t.Fatalf("writer did not wait for lock: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("writer returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled writer remained blocked")
	}
	if readTestFile(t, config) != before {
		t.Fatal("canceled writer changed settings")
	}
}

func TestInterruptedProjectWriter(t *testing.T) {
	testCLI(t)
	const original = "# Team rules\n"
	writeTestFile(t, "AGENTS.md", original)
	writeTestFile(t, filepath.Join(".ax", "agents.lock"), "")
	lock, err := filelock.Acquire(filepath.Join(".ax", "agents.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runCLI(ctx, []string{"agents", "init"}, io.Discard, io.Discard)
	}()
	select {
	case err := <-done:
		t.Fatalf("writer did not wait for lock: %v", err)
	case <-time.After(75 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("writer returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled writer remained blocked")
	}
	if readTestFile(t, "AGENTS.md") != original {
		t.Fatal("canceled writer changed instructions")
	}
}

func TestInventoryInspectionPlanAndMigrationAgree(t *testing.T) {
	call := testCLI(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"gpt-6.3-sol","family":"gpt-sol","created":1794920000},{"id":"offline-2","family":"offline","created":1794920000}]}`)
	}))
	defer server.Close()
	commandOutput(t, call, "config", "set", "inventory.endpoint", server.URL)
	commandOutput(t, call, "config", "set", "inventory.account", "fixture")
	commandOutput(t, call, "models", "refresh")
	server.Close()
	for _, tc := range []struct{ selector, model string }{{"offline@latest", "offline-2"}, {"gpt-sol@latest", "gpt-6.3-sol"}} {
		commandOutput(t, call, "config", "set", "role.builder.model", tc.selector)
		got := commandOutput(t, call, "config", "get", "role.builder.model", "--json")
		var inspect settings.Setting
		if err := json.Unmarshal([]byte(got), &inspect); err != nil || inspect.Value != tc.model {
			t.Fatalf("config resolved %s as %s (%v)", tc.selector, got, err)
		}
		for _, args := range [][]string{{"models", "matrix", "--explain"}, {"harness", "show", "codex"}} {
			if output := commandOutput(t, call, args...); !strings.Contains(output, tc.model) {
				t.Fatalf("%v omitted the cache-resolved model %s: %s", args, tc.model, output)
			}
		}
		got = commandOutput(t, call, "plan", "_", "build", "--json", "--", "work")
		var p core.Plan
		if err := json.Unmarshal([]byte(got), &p); err != nil || p.Root.Model.ID != tc.model {
			t.Fatalf("planner resolved %s as %q (%v)", tc.selector, p.Root.Model.ID, err)
		}
	}
	s := seedTestStore(t, record.State{Contexts: []record.Context{
		{Host: "codex", Role: "builder", Model: "gpt-6.2-sol", Run: "old", Kind: "transcript"},
		{Host: "codex", Role: "builder", Model: "gpt-6.3-sol", Run: "current", Kind: "transcript"},
	}})
	args := []string{"--on", "model-change", "--role", "builder"}
	if out := commandOutput(t, call, append([]string{"migrate", "plan"}, args...)...); !strings.Contains(out, "gpt-6.2-sol") || strings.Contains(out, "gpt-6.3-sol") {
		t.Fatalf("wrong migration preview: %s", out)
	}
	commandOutput(t, call, append([]string{"migrate", "apply"}, args...)...)
	st, err := s.Read()
	if err != nil || len(st.Contexts) != 1 || st.Contexts[0].Run != "current" || len(st.Archives) != 1 || st.Archives[0].Contexts[0].Run != "old" {
		t.Fatalf("wrong migration result: %+v (%v)", st, err)
	}
}

func TestReviewCountAndPlanFormats(t *testing.T) {
	call := testCLI(t)
	if _, err := call("run", "2x3", "review", "--agents", "2", "--dry-run", "--", "review the fixture"); err == nil || !strings.Contains(said(err), "at least one reviewer") {
		t.Fatalf("exact headcount allowed a review with no reviewer: %v", err)
	}
	if _, err := call("expand", "1x1", "build", "--max-parallel", "2"); err == nil || !strings.Contains(said(err), "hint: --max-parallel 3") {
		t.Fatalf("export exceeded the nested live-session limit: %v", err)
	}
	for _, format := range []string{"json", " JSON "} {
		out := commandOutput(t, call, "plan", ".x2", "build", "--format", format, "--input-tokens", "100", "--output-tokens", "100")
		var got struct {
			Cost json.RawMessage `json:"cost"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Cost) == 0 {
			t.Fatalf("invalid JSON cost output for %q: %v", format, err)
		}
	}
	const count = "99999999999999999999999999"
	for _, args := range [][]string{{"plan", count}, {"plan", "--shape", count}, {count}} {
		if _, err := call(args...); err == nil || !strings.Contains(said(err), "count is out of range") {
			t.Fatalf("overflow %v did not yield range error: %v", args, err)
		}
	}
	writeErr := errors.New("fixture write failure")
	if err := runCLI(t.Context(), []string{"plan", "_", "--json"}, failingWriter{writeErr}, io.Discard); !errors.Is(err, writeErr) {
		t.Fatalf("plan swallowed stdout failure: %v", err)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func fixtureGit(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git required for fixture")
	}
	return git
}

func runTestGit(t *testing.T, git string, args ...string) string {
	t.Helper()
	argv := append([]string{"-c", "user.name=Fixture", "-c", "user.email=ax@example.invalid", "-c", "commit.gpgSign=false"}, args...)
	output, err := exec.Command(git, argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return string(output)
}

func TestProjectExamplesLocksAndParentManifest(t *testing.T) {
	git := fixtureGit(t)
	call := testCLI(t)
	writeTestFile(t, "Package.swift", "// nested package fixture")
	writeTestFile(t, filepath.Join("sub", "data.txt"), "fixture")
	for _, dir := range []string{".", "sub"} {
		if got := commandOutput(t, call, "lang", "detect", "--project", dir); !strings.Contains(got, `"name": "Swift"`) {
			t.Fatalf("%s: %s", dir, got)
		}
	}
	runTestGit(t, git, "init", "-q")
	runTestGit(t, git, "add", ".")
	runTestGit(t, git, "commit", "-qm", "fixture")
	const example = "# Handwritten\n\n<PRE class=\"sample\">\n<!-- ax:begin -->\nOriginal example\n<!-- ax:end -->\n</PRE>\n"
	doc := filepath.Join("sub", "AGENTS.md")
	writeTestFile(t, doc, example)
	commandOutput(t, call, "agents", "init", "--project", "sub")
	if got := readTestFile(t, doc); !strings.HasPrefix(got, example+"\n<!-- ax:begin -->\n") || strings.Count(got, "<!-- ax:begin -->") != 2 {
		t.Fatalf("handwritten preformatted example changed: %q", got)
	}
	runTestGit(t, git, "add", doc)
	runTestGit(t, git, "commit", "-qm", "instructions")
	if got := runTestGit(t, git, "status", "--porcelain"); got != "" {
		t.Fatalf("instructions left untracked state: %q", got)
	}
	spec := filepath.Join(t.TempDir(), "lang.json")
	writeTestFile(t, spec, `{"name":"Sample","markers":["sample.yml"]}`)
	commandOutput(t, call, "lang", "register", spec, "--project", "sub")
	runTestGit(t, git, "add", filepath.Join("sub", ".ax", "languages.json"))
	runTestGit(t, git, "commit", "-qm", "registry")
	if got := runTestGit(t, git, "status", "--porcelain"); got != "" {
		t.Fatalf("registry left untracked state: %q", got)
	}
}

func TestResearchTeamRetainsExactResearchers(t *testing.T) {
	call := testCLI(t)
	for _, phases := range []string{"review", "review,integrate"} {
		commandOutput(t, call, "config", "set", "phases", phases, "--workflow", "research")
		commandOutput(t, call, "config", "set", "agents", "1", "--workflow", "research")
		cfg, err := settings.LoadFor(".", "", "", "codex")
		if err != nil {
			t.Fatal(err)
		}
		a := app{dir: ".", cfg: cfg, out: io.Discard, log: io.Discard}
		for _, count := range []int{2, 3} {
			team, err := a.researchRunner(count, "question", "")
			if err != nil {
				t.Fatal(err)
			}
			p, _, err := team.preparePlan("run")
			if err != nil || p.Root.Role != "orchestrator" || p.Headcount != count || len(p.Nodes) != count {
				t.Fatalf("configured phases %q with %d researchers: %+v (%v)", phases, count, p, err)
			}
			for _, n := range p.Nodes {
				if n.Role != "researcher" || !n.Fresh || n.Owner != p.Root.ID {
					t.Fatalf("unexpected team assignment %+v", n)
				}
			}
		}
	}
}

func TestResearchExecutionHonorsFeatureGates(t *testing.T) {
	call := testCLI(t)
	for _, tc := range []struct {
		disable string
		search  bool
		read    bool
	}{
		{"research.read", true, false},
		{"research.search", false, true},
		{"research", false, false},
	} {
		commandOutput(t, call, "disable", tc.disable, "--workflow", "research")
		cfg, err := settings.LoadFor(".", "", "research", "codex")
		if err != nil {
			t.Fatal(err)
		}
		a := app{dir: ".", cfg: cfg}
		opts := a.executionOptions(core.Plan{ResearchID: "fixture"}, "codex", cfg)
		if opts.ResearchBroker == nil || opts.ResearchBroker.SearchEnabled != tc.search || opts.ResearchBroker.ReadEnabled != tc.read {
			t.Fatalf("feature %s produced incorrect broker options: %+v", tc.disable, opts.ResearchBroker)
		}
		commandOutput(t, call, "enable", tc.disable, "--workflow", "research")
	}
}

func TestReadOnlyCostCapExcludesPatchDependentSessions(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "run", "_", "build", "--dry-run", "--read-only", "--host", "codex",
		"--phases", "review,fix,integrate", "--input-tokens", "1000000", "--output-tokens", "1000000",
		"--model", "reviewer=gpt-6.2-sol", "--max-cost", "72", "--json", "--", "Review the parser")
	var preview struct {
		core.Plan
		Cost struct {
			All struct {
				Sessions int
				Total    float64 `json:"estimated_total_usd"`
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Conditional != 0 || preview.Cost.All.Sessions != len(preview.Nodes)+1 || preview.Cost.All.Total != 72 {
		t.Fatal(preview.Conditional, preview.Cost.All)
	}
}

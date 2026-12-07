package main

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/failure"
)

func TestPlanWithNoShapeRecommendsOneAndPrintsTheAcceptingCommand(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "plan", "--host", "codex", "--", "Review the parser")
	if !strings.Contains(out, "Recommended  ") || !strings.Contains(out, "Accept  ax run ") || !strings.Contains(out, "-- 'Review the parser'") {
		t.Fatalf("no recommendation in:\n%s", out)
	}
	var p core.Plan
	if err := json.Unmarshal([]byte(commandOutput(t, call, "plan", "--json", "--", "Review the parser")), &p); err != nil || p.Recommended == nil || p.Recommended.Workflow != "review" {
		t.Fatalf("json recommendation: %v %+v", err, p.Recommended)
	}
	if shaped := commandOutput(t, call, "plan", ".x2", "review", "--", "Review the parser"); strings.Contains(shaped, "Recommended") {
		t.Fatalf("a given shape was second-guessed:\n%s", shaped)
	}
}

func TestRecommendationKeepsANamedWorkflowAndStaysOutOfRun(t *testing.T) {
	call := testCLI(t)
	var p core.Plan
	if err := json.Unmarshal([]byte(commandOutput(t, call, "plan", "review", "--json", "--", "Add a flag")), &p); err != nil || p.Workflow != "review" || p.Recommended == nil {
		t.Fatalf("workflow not kept: %v %s %+v", err, p.Workflow, p.Recommended)
	}
	var run core.Plan
	out := commandOutput(t, call, "run", "--dry-run", "--json", "--", "Add a flag")
	if err := json.Unmarshal([]byte(out), &run); err != nil || run.Recommended != nil || run.Shape != "_" {
		t.Fatalf("run recommended or changed the default: %v %s %+v", err, run.Shape, run.Recommended)
	}
}

func TestLeadWorkflowsOnTheCommandLine(t *testing.T) {
	call := testCLI(t)
	var p core.Plan
	if err := json.Unmarshal([]byte(commandOutput(t, call, "plan", "2x2", "review,build", "--json", "--", "t")), &p); err != nil || len(p.Workflows) != 2 || p.Delegated != 6 {
		t.Fatalf("2x2 review,build: %v %+v", err, p.Workflows)
	}
	table := commandOutput(t, call, "plan", "2x2", "build+review", "--format", "table", "--", "t")
	if !strings.Contains(table, "lead 1") || !strings.Contains(table, "FOLLOWS") {
		t.Errorf("table does not show the dependency:\n%s", table)
	}
	_, err := call("plan", "2x2", "review,build,fix", "--", "t")
	if failure.Status(err) != failure.StatusMisused || !strings.Contains(said(err), "hint: ax plan 2x2 review,build") {
		t.Errorf("count mismatch: %q", said(err))
	}
	_, err = call("plan", "2x2", "reviw,build", "--", "t")
	if failure.Status(err) != failure.StatusMisused || !strings.Contains(said(err), "review is the nearest") {
		t.Errorf("unknown workflow: %q", said(err))
	}
}

func TestProjectFactsFindGitSizeAndChecks(t *testing.T) {
	dir := t.TempDir()
	if got := projectFacts(dir, false); got.Git || got.Checks || got.Files != 0 {
		t.Fatalf("empty directory: %+v", got)
	}
	writeTestFile(t, filepath.Join(dir, ".git", "HEAD"), "ref")
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module x")
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a")
	writeTestFile(t, filepath.Join(dir, "sub", "b.go"), "package b")
	writeTestFile(t, filepath.Join(dir, "sub", "c.py"), "")
	writeTestFile(t, filepath.Join(dir, "node_modules", "d.js"), "")
	got := projectFacts(filepath.Join(dir, "sub"), false)
	if !got.Git || got.Checks || got.Files != 2 {
		t.Fatalf("subdirectory: %+v", got)
	}
	got = projectFacts(dir, false)
	if !got.Git || !got.Checks || got.Files != 3 || got.Languages[0] != "go" {
		t.Fatalf("root: %+v", got)
	}
}

func TestLowParallelLimitWarnsInPlanAndStopsExpand(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "plan", "1x1", "build", "--max-parallel", "2", "--format", "table", "--", "t")
	if !strings.Contains(out, "--max-parallel 3") {
		t.Errorf("plan lacks the working limit:\n%s", out)
	}
	if _, err := call("expand", "1x1", "build", "--max-parallel", "2", "--", "t"); failure.Status(err) != failure.StatusMisused || !strings.Contains(said(err), "hint: --max-parallel 3") {
		t.Errorf("expand: %q", said(err))
	}
}

func TestExistingSessionExportGivesARunID(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "expand", ".x2", "build", "--existing-session", "--", "t")
	if !strings.Contains(out, "Run  ") || !strings.Contains(out, "Progress  ax progress ") {
		t.Errorf("no run id in export:\n%s", out)
	}
}

func TestMalformedShapeIsAUsageErrorWithExampleHint(t *testing.T) {
	call := testCLI(t)
	_, err := call("plan", "2y5", "build", "--", "t")
	lines := said(err)
	if failure.Status(err) != failure.StatusMisused || !strings.Contains(lines, "hint: ax plan 2x5 build") {
		t.Errorf("2y5: status %d, %q", failure.Status(err), lines)
	}
}

func TestNestedBuildExpandsAtAdvertisedParallelism(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "expand", "2x5", "build", "--max-parallel", "4", "--", "task")
	out := commandOutput(t, call, "plan", "2x5", "build", "--max-parallel", "2", "--format", "table", "--", "task")
	match := regexp.MustCompile(`--max-parallel (\d+)`).FindStringSubmatch(out)
	if len(match) != 2 {
		t.Fatalf("missing hint: %s", out)
	}
	commandOutput(t, call, "expand", "2x5", "build", "--max-parallel", match[1], "--", "task")
}

func TestCurrentSessionRecommendationKeepsTheThread(t *testing.T) {
	call := testCLI(t)
	project := t.TempDir()
	out := commandOutput(t, call, "plan", "--project", project, "--existing-session", "--session-model", "openai/gpt-6.2-sol", "--session-effort", "high", "--input-tokens", "20", "--output-tokens", "10", "--max-cost", "5", "--json", "--", "Review the parser")
	var plan core.Plan
	if err := json.Unmarshal([]byte(out), &plan); err != nil || plan.Recommended == nil {
		t.Fatalf("%s, %v", out, err)
	}
	accept := plan.Recommended.Accept
	for _, want := range []string{"ax expand ", "--existing-session", "--session-model 'openai/gpt-6.2-sol'", "--session-effort 'high'", "--project " + shellQuote(project), "--max-cost '5'"} {
		if !strings.Contains(accept, want) {
			t.Errorf("accept: %s, missing %s", accept, want)
		}
	}
}

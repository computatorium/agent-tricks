package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/record"
)

func TestGoalWorkflow(t *testing.T) {
	call := testCLI(t)
	read := func(sub string) record.GoalView {
		t.Helper()
		raw := commandOutput(t, call, "goal", sub, "--json")
		var goal record.GoalView
		if err := json.Unmarshal([]byte(raw), &goal); err != nil {
			t.Fatalf("cannot read goal: %s (%v)", raw, err)
		}
		return goal
	}
	if empty := read("status"); empty.Outcome != "" || empty.Checks == nil || len(empty.Checks) != 0 {
		t.Fatalf("unexpected empty view: %+v", empty)
	}
	const (
		outcome = "Validate quoted text\n--including flags"
		note    = "--fixture returned the keyed error"
		check   = "go test ./..."
		second  = "go vet ./..."
	)
	commandOutput(t, call, "goal", "set", "--check", check, "--check", second, "--", outcome)
	commandOutput(t, call, "goal", "evidence", "--", note)
	commandOutput(t, call, "goal", "evidence", "--check", check, "--", "passed on candidate")
	status := read("status")
	if status.Outcome != outcome || !slices.Equal(status.Evidence, []string{note}) ||
		len(status.Checks) != 2 || !slices.Equal(status.Checks[0].Evidence, []string{"passed on candidate"}) || len(status.Checks[1].Evidence) != 0 {
		t.Fatalf("wrong goal evidence: %+v", status)
	}
	handoff := commandOutput(t, call, "goal", "handoff")
	pending, recorded := strings.Index(handoff, "pending check "+second), strings.Index(handoff, "check evidence "+check)
	if pending < 0 || recorded < pending || !strings.Contains(handoff, "Continue with ax plan --goal.") {
		t.Fatalf("wrong handoff: %s", handoff)
	}
	if got := commandOutput(t, call, "goal", "handoff", "--json"); got != commandOutput(t, call, "goal", "--json") {
		t.Fatalf("machine handoff differs from status: %s", got)
	}

	commandOutput(t, call, "goal", "update", "--check", check)
	if got := read("status"); len(got.Checks) != 1 || len(got.Checks[0].Evidence) != 1 {
		t.Fatalf("update dropped active evidence: %+v", got)
	}
	commandOutput(t, call, "goal", "update", "--clear-checks")
	commandOutput(t, call, "goal", "update", "--check", check)
	got := read("handoff")
	if len(got.Checks) != 1 || len(got.Checks[0].Evidence) != 0 || len(got.PreviousChecks) != 1 ||
		!slices.Equal(got.PreviousChecks[0].Evidence, []string{"passed on candidate"}) || !slices.Equal(got.Evidence, []string{note}) {
		t.Fatalf("re-added check inherited stale evidence or lost history: %+v", got)
	}
}

func TestGoalRejectsInvalidArguments(t *testing.T) {
	call := testCLI(t)
	commandOutput(t, call, "goal", "set", "initial", "--check", "go test ./...")
	before := commandOutput(t, call, "goal", "--json")
	for _, args := range [][]string{
		{"set", "  "},
		{"update"},
		{"update", "--clear-checks", "--check", "go test ./..."},
		{"update", "--check", "go test ./... && go vet ./..."},
		{"update", "--json", "changed"},
		{"evidence", "text", "--check", "go test ./...", "--check", "go test ./missing"},
		{"status", "--check", "go test ./..."},
		{"handoff", "--", "extra"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if out, err := call(append([]string{"goal"}, args...)...); out != "" || failure.Status(err) != failure.StatusMisused {
				t.Fatalf("invalid goal command: output %q, error %v", out, err)
			}
			if after := commandOutput(t, call, "goal", "--json"); after != before {
				t.Fatalf("invalid goal command changed state: %s", after)
			}
		})
	}
}

func TestPlanUsesGoalForRecommendation(t *testing.T) {
	call := testCLI(t)
	const outcome = "Review fixture coverage"
	const check = "go test ./..."
	if _, err := call("plan", "--goal", "--json"); err == nil || !strings.Contains(said(err), "ax goal set OUTCOME") {
		t.Fatalf("plan with no goal did not give a remedy: %v", err)
	}
	commandOutput(t, call, "goal", "set", outcome, "--check", check)
	raw := commandOutput(t, call, "plan", "--goal", "--json")
	var plan core.Plan
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		t.Fatalf("invalid plan: %s (%v)", raw, err)
	}
	if plan.Workflow != "review" || plan.Task != outcome || !slices.Equal(plan.Checks, []string{check}) ||
		plan.Recommended == nil || !strings.Contains(plan.Recommended.Accept, "--check '"+check+"'") {
		t.Fatalf("recommendation did not use the goal: workflow=%q task=%q checks=%v recommendation=%+v", plan.Workflow, plan.Task, plan.Checks, plan.Recommended)
	}

	raw = commandOutput(t, call, "plan", "_", "build", "--goal", "--check", "go vet ./...", "--json", "--", "Implement a fixture")
	plan = core.Plan{}
	if err := json.Unmarshal([]byte(raw), &plan); err != nil || plan.Task != "Implement a fixture\nProject goal: "+outcome ||
		!slices.Equal(plan.Checks, []string{check, "go vet ./..."}) {
		t.Fatalf("goal did not combine with the explicit task and checks: %s (%v)", raw, err)
	}
}

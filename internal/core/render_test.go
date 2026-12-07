package core

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agenttricks/internal/prompts"
	"agenttricks/internal/settings"
)

func TestRenderCountsAndOwners(t *testing.T) {
	exact := 5
	for _, tc := range []struct {
		name, countMode, summary, ownerRow string
		headcount                          *int
	}{
		{"each", "each", "12 required + 0 conditional", "| 2 | orchestrator-1 | 5 | builder-1, builder-3, builder-5, builder-7, builder-9 |", nil},
		{"total", "total", "7 required + 0 conditional", "| 2 | orchestrator-1 | 3 | builder-1, builder-3, builder-5 |", nil},
		{"headcount", "each", "5 required + 0 conditional", "| 2 | orchestrator-1 | 2 | builder-1, builder-3 |", &exact},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Build(Request{Shape: "2x_x5", Workflow: "orchestrate", CountMode: tc.countMode, Headcount: tc.headcount},
				settings.Config{Provider: "openai", MaxParallel: 32})
			if err != nil {
				t.Fatal(err)
			}
			for format, want := range map[string][]string{
				"":         {tc.summary, "root (orchestrator)", "orchestrator-1", "builder-1", "assigned brief", "fresh"},
				"markdown": {tc.summary, tc.ownerRow, "| 1 | root | 2 | orchestrator-1, orchestrator-2 |", "launch exactly", "host’s native agent tools"},
			} {
				got, err := Render(p, format)
				assertRenderContains(t, got, err, want...)
			}
		})
	}
}

func TestRenderPreservesTaskAndProtectsTerminalOutput(t *testing.T) {
	task := "Keep 2x_x5.diff\n\twith \"quoted text\"\x1b[0m\u009b2J"
	p, err := Build(Request{Shape: ".", Workflow: "build", Task: task, ExistingSession: true,
		SessionModel: "actual\rmodel\u202e", Checks: []string{"go test ./..."}},
		settings.Config{Provider: "openai", MaxParallel: 1})
	if err != nil {
		t.Fatal(err)
	}
	table, err := Render(p, "table")
	assertRenderContains(t, table, err, `2x_x5.diff\n\twith "quoted text"\x1b[0m\u009b2J`, `current-session/actual\rmodel\u202e`, "go test ./...")
	if strings.ContainsAny(table, "\x1b\u009b\r\t\u202e") {
		t.Fatalf("table contains literal control characters: %q", table)
	}
	prompt, err := Render(p, "prompt")
	assertRenderContains(t, prompt, err, "## Task\n\n"+task, "go test ./...")
	encoded, err := Render(p, "json")
	if err != nil {
		t.Fatal(err)
	}
	var decoded Plan
	if err := json.Unmarshal([]byte(encoded), &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, decoded) {
		t.Fatalf("JSON changed the plan:\nwant %+v\ngot  %+v", p, decoded)
	}
}

func TestRenderShowsReviewGatesAndModelMetadata(t *testing.T) {
	const reviewDirection = "Find a failing boundary case in the candidate."
	p, err := Build(Request{
		Shape: ".x1", Workflow: "build", Mode: "adversarial", Phases: []string{"review", "fix", "integrate"},
		Prompts: prompts.Set{"review.adversarial": {Text: reviewDirection}},
	},
		settings.Config{Provider: "openai", MaxParallel: 3, Repairs: 1})
	if err != nil {
		t.Fatal(err)
	}
	m := &p.Root.Model
	m.Snapshot, m.Digest = "snapshot-identity", "sha256:abcdef"
	m.Notice, m.Alternative = "Account access is required", "Default replaced with medium"
	p.Warnings = []Warning{{Code: "model", Message: "Model has not been verified by the host", Fix: "Check the model with ax models."}}
	table, err := Render(p, "compact")
	assertRenderContains(t, table, err, "3 required + 3 conditional", "fresh, read-only", "integration-review",
		"Account access is required", "Default replaced with medium", p.Warnings[0].Message, p.Warnings[0].Fix)
	prompt, err := Render(p, "md")
	assertRenderContains(t, prompt, err, "A finding is accepted for repair.", "fixer-1 produces an updated candidate.",
		"integrator-1 makes a material edit.", reviewDirection, "snapshot snapshot-identity", "digest sha256:abcdef",
		m.ID, m.Route, m.NativeEffort, m.EffortParameter, m.Notice, m.Alternative, p.Warnings[0].Message, p.Warnings[0].Fix)
	reviewer, err := WorkerPrompt(p, "reviewer-1")
	assertRenderContains(t, reviewer, err, reviewDirection)
	if _, err := Render(p, "bogus"); err == nil {
		t.Fatal("unknown format accepted")
	}
}

func assertRenderContains(t *testing.T, got string, err error, want ...string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range want {
		if !strings.Contains(got, part) {
			t.Errorf("render missing %q in:\n%s", part, got)
		}
	}
}

func TestRenderForASCIIReaderHasNoFancyGlyphs(t *testing.T) {
	p, err := Build(Request{Shape: "2x_x5", Workflow: "orchestration", Task: "x"}, settings.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"table", "compact", "markdown"} {
		plain, err := RenderFor(p, format, Capabilities{ASCII: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range plain {
			if r > 127 && r != '\n' {
				t.Errorf("%s: non-ASCII %q left in ASCII output", format, r)
				break
			}
		}
	}
}

func TestExportFramingComesFromOverridablePrompts(t *testing.T) {
	set := prompts.Defaults()
	set["frame.execution"] = prompts.Entry{Text: "CUSTOM EXECUTION", Source: "user"}
	p, err := Build(Request{Shape: "2x_x5", Workflow: "build", Task: "t", Prompts: set}, settings.Default())
	if err != nil {
		t.Fatal(err)
	}
	out, _ := Render(p, "prompt")
	if !strings.Contains(out, "CUSTOM EXECUTION") || strings.Contains(out, "native agent tools") {
		t.Fatal("the execution paragraph must come from the frame.execution prompt")
	}
	if strings.Count(out, "frame.execution") != 0 {
		t.Fatal("frame keys are not guidance")
	}
	for _, once := range []string{"distinct scope", "one owner"} {
		if n := strings.Count(out, once); n != 1 {
			t.Errorf("%q appears %d times in the export", once, n)
		}
	}
}

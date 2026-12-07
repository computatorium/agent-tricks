package core

import (
	"fmt"
	"strings"
	"testing"

	"agenttricks/internal/catalog"
	"agenttricks/internal/prompts"
	"agenttricks/internal/settings"
)

func TestExistingRootReportsActualSettings(t *testing.T) {
	cfg := settings.Config{Provider: "openai", MaxParallel: 4, Roles: map[string]settings.Role{"reviewer": {Model: "sol", Effort: "xhigh"}}}
	p, err := Build(Request{Shape: ".", Workflow: "review", ExistingSession: true, SessionModel: "gpt-6.2-sol", SessionEffort: "medium"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, w := range p.Warnings {
		lines = append(lines, w.Message+" "+w.Fix)
	}
	warnings := strings.Join(lines, "\n")
	if p.Root.Fresh || p.Root.Model.ID != "gpt-6.2-sol" || p.Root.Model.NativeEffort != "medium" || !strings.Contains(warnings, "needs a fresh read-only session") || !strings.Contains(warnings, "xhigh") || strings.Contains(warnings, "Launch a fresh root") {
		t.Fatalf("existing root: %+v, warnings %q", p.Root, warnings)
	}
}

func TestWorkerPromptPreservesTaskAndScope(t *testing.T) {
	task := "Audit filename 2x_x5.go and keep \".x2 review\" as a literal."
	cfg := settings.Config{Provider: "openai", MaxParallel: 4}
	p, err := Build(Request{Shape: "2x_x5", Workflow: "orchestration", Task: task, Checks: []string{"go test ./..."}}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p.Delegated != 12 || len(p.Nodes) != 12 || !p.Root.Fresh {
		t.Fatalf("unexpected plan: %+v", p)
	}
	got, err := WorkerPrompt(p, "builder-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{task, "orchestrator-1", "go test ./...", "revision or patch path"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if _, err := WorkerPrompt(p, "invented"); err == nil {
		t.Fatal("unknown worker accepted")
	}
}

func TestWorkerPromptScopesDirectAssignees(t *testing.T) {
	p, err := Build(Request{Shape: ".x1", Workflow: "fix", Task: "Repair the escaping bug."}, settings.Default())
	if err != nil {
		t.Fatal(err)
	}
	got, err := WorkerPrompt(p, p.Root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := AssignmentPrompt(p, p.Root, []string{"fixer-1"}); got != want {
		t.Fatalf("prompt mismatch:\n%s\nwanted:\n%s", got, want)
	}
	if !strings.Contains(got, "Owned assignments: fixer-1.") || strings.Contains(got, "reviewer-1") {
		t.Fatalf("incorrect scope request:\n%s", got)
	}
	p.Nodes[0].Scoped = false
	p.Nodes[0].Phase = "delegation"
	legacy, err := WorkerPrompt(p, p.Root.ID)
	if err != nil || legacy != got {
		t.Fatalf("legacy delegation prompt changed: %v\n%s", err, legacy)
	}
}

func BenchmarkBuildWithInventory(b *testing.B) {
	req := Request{Shape: "2x_x5", Workflow: "orchestration", Task: "Preserve parser spans.", Models: make([]catalog.Model, 1000)}
	for i := range req.Models {
		req.Models[i] = catalog.Model{Route: "lab", Provider: "lab", ID: fmt.Sprintf("team/model-%04d", i)}
	}
	cfg := settings.Config{Provider: "openai", MaxParallel: 4}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Build(req, cfg); err != nil {
			b.Fatal(err)
		}
	}
}

func TestHostDefaultsResolveAcrossRoles(t *testing.T) {
	for _, h := range []string{"codex", "claude", "pi", "agy"} {
		t.Run(h, func(t *testing.T) {
			cfg := settings.Default()
			if err := cfg.UseHarness(h); err != nil {
				t.Fatal(err)
			}
			p, err := Build(Request{Shape: "1x1x1", Workflow: "orchestration", Phases: []string{"review", "fix", "integrate"}}, cfg)
			if err != nil {
				t.Fatal(err)
			}
			roles := map[string]bool{}
			for _, a := range p.Nodes {
				if a.Model.ID == "" || a.Model.Provider != cfg.Provider || a.Model.Route != cfg.Provider {
					t.Fatalf("invalid %s binding: %+v", a.Role, a.Model)
				}
				roles[a.Role] = true
			}
			if len(roles) != 6 {
				t.Fatal(roles)
			}
		})
	}
}

func TestConfiguredZeroAndWorkflowLeafRoles(t *testing.T) {
	cfg := settings.Default()
	if err := cfg.Set("agents", "0", "project config"); err != nil {
		t.Fatal(err)
	}
	typed, err := Build(Request{Shape: ".x2", Workflow: "review"}, cfg)
	if err != nil || typed.Delegated != 2 {
		t.Fatalf("a count typed in the shape must beat the agents setting: %+v, %v", typed.Delegated, err)
	}
	if err := cfg.Set("agents", "1", "invocation"); err != nil {
		t.Fatal(err)
	}
	if flagged, err := Build(Request{Shape: ".x2", Workflow: "review"}, cfg); err != nil || flagged.Delegated != 1 {
		t.Fatalf("the --agents flag must beat the shape: %v, %v", flagged.Delegated, err)
	}
	if err := cfg.Set("agents", "0", "project config"); err != nil {
		t.Fatal(err)
	}
	solo, err := Build(Request{Shape: ".", Workflow: "review"}, cfg)
	if err != nil || solo.Delegated != 0 {
		t.Fatalf("explicit zero agent budget: %+v, %v", solo, err)
	}
	cfg = settings.Default()
	for _, wf := range []struct{ name, role, phase string }{{"audit", "reviewer", "review"}, {"fix", "fixer", "direct-fix"}, {"integrate", "integrator", "integrate"}} {
		p, err := Build(Request{Shape: "1x_x5", Workflow: wf.name}, cfg)
		if err != nil {
			t.Fatal(err)
		}
		var leaves int
		for _, n := range p.Nodes {
			if n.Role == "builder" {
				t.Fatalf("%s has writable builder: %+v", wf.name, n)
			}
			if n.Role == wf.role && n.Phase == wf.phase {
				leaves++
				if n.Owner != "orchestrator-1" || !n.Scoped || n.Conditional || n.Role == "reviewer" && !n.Fresh {
					t.Errorf("%s bad leaf contract: %+v", wf.name, n)
				}
			}
		}
		if leaves != 5 {
			t.Fatalf("%s leaves: %d", wf.name, leaves)
		}
	}
	integrate, err := Build(Request{Shape: "_", Workflow: "integrate"}, cfg)
	if err != nil || integrate.Root.Phase != "integrate" || integrate.Conditional != 1 || integrate.Nodes[0].Phase != "integration-review" || !integrate.Nodes[0].Fresh {
		t.Fatalf("solo integration: %+v, %v", integrate, err)
	}
}

func TestPlanSuggestsAccordingToSuggestShow(t *testing.T) {
	build := func(show string) Plan {
		cfg := settings.Default()
		if show != "" {
			if err := cfg.Set("suggest.show", show, "test"); err != nil {
				t.Fatal(err)
			}
		}
		if err := cfg.Set("effort", "low", "test"); err != nil {
			t.Fatal(err)
		}
		p, err := Build(Request{Shape: "_", Workflow: "build", Task: "Find the root cause of the intermittent deadlock"}, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := build("")
	if len(p.Suggestions) == 0 || p.Suggestions[0].Effort != "high" {
		t.Fatalf("no suggestion for a hard task at low effort: %+v", p.Suggestions)
	}
	table, _ := Render(p, "table")
	prompt, _ := Render(p, "prompt")
	if !strings.Contains(table, "Suggest  ") || strings.Contains(prompt, "Suggest") {
		t.Fatalf("suggestion belongs in plan views only:\n%s", table)
	}
	if off := build("off"); len(off.Suggestions) != 0 {
		t.Fatalf("suggest.show=off still suggests: %+v", off.Suggestions)
	}
}

func TestWorkflowTableResolvesAliasesAndRejectsUnknownNames(t *testing.T) {
	cfg := settings.Default()
	for _, name := range []string{"reviewer", "grading", "security-review", "orchestrate", "integrate", "fixer"} {
		w, ok := settings.LookupWorkflow(name)
		if !ok || prompts.Set(nil).Get(prompts.WorkflowKey(name)).Text != prompts.Set(nil).Get("workflow."+w.Name).Text {
			t.Errorf("%s does not resolve through the table: %+v %v", name, w, ok)
		}
	}
	if _, err := Build(Request{Shape: ".x1", Workflow: "buidl", Task: "x"}, cfg); err == nil || !strings.Contains(err.Error(), "unknown workflow") {
		t.Errorf("a misspelt workflow built a plan: %v", err)
	}
	custom := prompts.Set{"workflow.mine": {Text: "do mine"}}
	if _, err := Build(Request{Shape: ".x1", Workflow: "mine", Task: "x", Prompts: custom}, cfg); err != nil {
		t.Errorf("a custom workflow with a prompt must build: %v", err)
	}
}

func TestNotShapeError(t *testing.T) {
	err := NotShapeError("2y5")
	if err == nil || !strings.Contains(err.Error(), "not a shape") || !strings.Contains(err.Error(), "2x5") || !strings.Contains(err.Error(), "2x_x5") {
		t.Fatal(err)
	}
	for word, want := range map[string]bool{"2y5": true, " 2Y5 ": true, "review": false, "2x5": false, "plan": false, "x": false} {
		if got := LooksLikeShapeTypo(word); got != want {
			t.Errorf("LooksLikeShapeTypo(%q) = %v", word, got)
		}
	}
	if NearestShape("2y5") != "2x5" {
		t.Fatal(NearestShape("2y5"))
	}
}

func TestFixerWaveShapeAndFormatError(t *testing.T) {
	cfg := settings.Default()
	p, err := Build(Request{Shape: ".x3", Workflow: "fix"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	waves := map[int]int{}
	for _, n := range p.Nodes {
		if n.Phase == "direct-fix" {
			waves[n.Wave]++
		}
	}
	if len(waves) != 1 {
		t.Fatalf("direct fixers ran in %d waves: %v", len(waves), waves)
	}
	if _, err := Render(p, "bogus"); err == nil || !strings.Contains(err.Error(), "text, markdown, md, prompt, plain") {
		t.Fatal(err)
	}
}

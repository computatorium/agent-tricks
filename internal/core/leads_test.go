package core

import (
	"strings"
	"testing"

	"agenttricks/internal/failure"
	"agenttricks/internal/prompts"
	"agenttricks/internal/settings"
)

func TestParseLeadWorkflows(t *testing.T) {
	for _, c := range []struct {
		spec    string
		want    []LeadWork
		wantErr string
	}{
		{"build", []LeadWork{{"build", false}}, ""},
		{" Review,Build ", []LeadWork{{"review", false}, {"build", false}}, ""},
		{"build+review", []LeadWork{{"build", false}, {"review", true}}, ""},
		{"build,review+fix", []LeadWork{{"build", false}, {"review", false}, {"fix", true}}, ""},
		{"reviewers,builder", []LeadWork{{"review", false}, {"build", false}}, ""},
		{"review,,build", nil, "a name is missing"},
		{"reviw,build", nil, `unknown workflow "reviw"`},
	} {
		got, err := ParseLeadWorkflows(c.spec, nil)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%q: error %v, want %q", c.spec, err, c.wantErr)
			}
			continue
		}
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%q = %v, %v", c.spec, got, err)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q lead %d = %v, want %v", c.spec, i, got[i], c.want[i])
			}
		}
	}
}

func TestUnknownWorkflowOffersNearestAndExitsAsUsage(t *testing.T) {
	err := UnknownWorkflow("reviw")
	if failure.Status(err) != failure.StatusMisused || !strings.Contains(strings.Join(failure.Lines(err), "\n"), "hint: review is the nearest") {
		t.Fatalf("lines %q status %d", failure.Lines(err), failure.Status(err))
	}
}

func leadConfig() settings.Config {
	return settings.Config{Provider: "openai", MaxParallel: 8, Roles: map[string]settings.Role{}}
}

func TestLeadsDoDifferentWork(t *testing.T) {
	p, err := Build(Request{Shape: "2x2", Workflow: "review,build", Task: "t", Checks: []string{"go test ./..."}}, leadConfig())
	if err != nil {
		t.Fatal(err)
	}
	if p.Workflow != "review,build" || len(p.Workflows) != 2 || p.Delegated != 6 {
		t.Fatalf("plan %s %v delegated %d", p.Workflow, p.Workflows, p.Delegated)
	}
	ids := map[string]Assignment{}
	for _, a := range p.Nodes {
		if _, dup := ids[a.ID]; dup {
			t.Fatalf("duplicate id %s", a.ID)
		}
		ids[a.ID] = a
	}
	for _, a := range p.Nodes {
		if a.Owner != "root" {
			if _, ok := ids[a.Owner]; !ok {
				t.Errorf("%s has unknown owner %s", a.ID, a.Owner)
			}
		}
		wantRole := map[int]string{1: "reviewer", 2: "builder"}[a.Lead]
		if a.Role != "orchestrator" && a.Role != wantRole {
			t.Errorf("%s in lead %d (%s) has role %s", a.ID, a.Lead, a.Workflow, a.Role)
		}
		switch a.Role {
		case "builder":
			if a.Writes == "nothing" || len(a.Checks) != 1 {
				t.Errorf("builder %s: writes %q checks %v", a.ID, a.Writes, a.Checks)
			}
		case "reviewer":
			if a.Writes != "nothing" || len(a.Checks) != 0 {
				t.Errorf("reviewer %s: writes %q checks %v", a.ID, a.Writes, a.Checks)
			}
		}
	}
	if p.Waves < 2 || p.Nodes[len(p.Nodes)-1].Wave > p.Waves {
		t.Errorf("waves %d, last node wave %d", p.Waves, p.Nodes[len(p.Nodes)-1].Wave)
	}
}

func TestFollowingLeadStartsAfterThePreviousOne(t *testing.T) {
	p, err := Build(Request{Shape: "2x2", Workflow: "build+review", Task: "t"}, leadConfig())
	if err != nil {
		t.Fatal(err)
	}
	lastBuilderWave, firstReviewWave := 0, 1<<30
	for _, a := range p.Nodes {
		if a.Lead == 1 {
			lastBuilderWave = max(lastBuilderWave, a.Wave)
		}
		if a.Lead == 2 {
			firstReviewWave = min(firstReviewWave, a.Wave)
			if a.Follows != 1 {
				t.Errorf("%s follows %d, want 1", a.ID, a.Follows)
			}
		}
	}
	if firstReviewWave <= lastBuilderWave {
		t.Errorf("review starts in wave %d, builders end in wave %d", firstReviewWave, lastBuilderWave)
	}
	prompt, err := WorkerPrompt(p, "orchestrator-2")
	if err != nil || !strings.Contains(prompt, "Start after lead 1 finishes") {
		t.Errorf("prompt lacks the dependency: %v\n%s", err, prompt)
	}
}

func TestSideBySideLeadsShareWavesWhenTheLimitAllows(t *testing.T) {
	cfg := leadConfig()
	p, err := Build(Request{Shape: "2x1", Workflow: "review,build", Task: "t"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p.Waves != 2 {
		t.Errorf("side-by-side leads took %d waves, want 2", p.Waves)
	}
	cfg.MaxParallel = 3
	p, err = Build(Request{Shape: "2x1", Workflow: "review,build", Task: "t"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if p.Waves != 4 {
		t.Errorf("with a limit of 3 the leads took %d waves, want 4", p.Waves)
	}
}

func TestLeadWorkflowCountMismatchIsAUsageErrorWithExample(t *testing.T) {
	for _, c := range []struct{ shape, flows string }{{"2x5", "review,build,fix"}, {"3x2", "review,build"}, {".x2", "a,b,c"}} {
		flows := strings.ReplaceAll(c.flows, "a,b,c", "build,review,fix")
		_, err := Build(Request{Shape: c.shape, Workflow: flows, Task: "t"}, leadConfig())
		lines := strings.Join(failure.Lines(err), "\n")
		if err == nil || failure.Status(err) != failure.StatusMisused || !strings.Contains(lines, "hint: ax plan "+c.shape) {
			t.Errorf("%s %s: %q (status %d)", c.shape, flows, lines, failure.Status(err))
		}
	}
}

func TestOneWorkflowStillAppliesToEveryLead(t *testing.T) {
	p, err := Build(Request{Shape: "2x3", Workflow: "review", Task: "t"}, leadConfig())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Workflows) != 0 || p.Delegated != 8 {
		t.Errorf("workflows %v delegated %d", p.Workflows, p.Delegated)
	}
	for _, a := range p.Nodes {
		if a.Lead != 0 || a.Role != "reviewer" && a.Role != "orchestrator" {
			t.Errorf("%s lead %d role %s", a.ID, a.Lead, a.Role)
		}
	}
}

func TestCustomWorkflowNamesWorkInALeadList(t *testing.T) {
	set := prompts.Set{prompts.WorkflowKey("mine"): {Text: "do mine", Source: "user"}}
	if _, err := Build(Request{Shape: ".x2", Workflow: "mine,build", Task: "t", Prompts: set}, leadConfig()); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(Request{Shape: ".x2", Workflow: "mine,build", Task: "t"}, leadConfig()); err == nil {
		t.Fatal("an undefined custom workflow was accepted")
	}
}

func TestEveryAssignmentSaysWhatItDoesAndMayWrite(t *testing.T) {
	for _, flow := range []string{"build", "review", "fix", "integrate", "build+review"} {
		shape := ".x2"
		if strings.Contains(flow, "+") {
			shape = "2x1"
		}
		p, err := Build(Request{Shape: shape, Workflow: flow, Task: "t"}, leadConfig())
		if err != nil {
			t.Fatalf("%s: %v", flow, err)
		}
		for _, a := range append([]Assignment{p.Root}, p.Nodes...) {
			if a.Does == "" || a.Writes == "" {
				t.Errorf("%s %s lacks does %q or writes %q", flow, a.ID, a.Does, a.Writes)
			}
		}
	}
	p, err := Build(Request{Shape: ".x2", Workflow: "build", Task: "t", ReadOnly: true}, leadConfig())
	if err != nil {
		t.Fatal(err)
	}
	if p.Nodes[0].Writes != "nothing" {
		t.Errorf("a read-only run lets a builder write: %q", p.Nodes[0].Writes)
	}
}

func TestWaveOrderAndOwnerCapacity(t *testing.T) {
	for _, readonly := range []bool{true, false} {
		for _, tc := range []struct {
			shape, work string
			capacity    int
		}{{"2x5", "build", 4}, {"2x1", "review,build", 8}} {
			cfg := leadConfig()
			cfg.MaxParallel = tc.capacity
			p, err := Build(Request{Shape: tc.shape, Workflow: tc.work, Task: "inspect", ReadOnly: readonly}, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if need := RequiredParallel(p); need > cfg.MaxParallel {
				t.Fatalf("%s needs %d", tc.shape, need)
			}
			last := 0
			for _, n := range p.Nodes {
				if n.Wave < last {
					t.Fatalf("out of order: %+v", p.Nodes)
				}
				last = n.Wave
			}
			if tc.work == "review,build" && p.Waves != 2 {
				t.Fatalf("parallel leads take %d waves", p.Waves)
			}
		}
	}
}

func TestLeadDependenciesAndSharedBudget(t *testing.T) {
	req := Request{Shape: "2x1", Workflow: "fix,fix", MaxDelegates: 6}
	p, err := Build(req, leadConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range p.Nodes {
		if n.After != "" && !strings.HasPrefix(n.Condition, n.After+" ") {
			t.Fatalf("condition references a different lead: %+v", n)
		}
	}
	req.MaxDelegates--
	if _, err := Build(req, leadConfig()); err == nil {
		t.Fatal("two teams exceeded the shared preview budget")
	}
	if _, err := Build(Request{Shape: "999999999x1", Workflow: "review,fix"}, leadConfig()); err == nil {
		t.Fatal("invalid lead count accepted")
	}
}

func TestReadOnlyPreviewDoesNotRequireARepository(t *testing.T) {
	p, err := Build(Request{Shape: ".x2", Workflow: "build", ReadOnly: true}, leadConfig())
	if err != nil {
		t.Fatal(err)
	}
	if got := Preflight(p, Facts{}, Estimates{}); len(got) != 0 {
		t.Errorf("read-only warnings: %+v", got)
	}
}

func TestRecommendationMatchesExplicitLeadCount(t *testing.T) {
	r := (Request{Task: "Review, fix and integrate", Workflow: "review,fix+integrate"}).Recommend(Project{Git: true})
	if _, err := Build(Request{Shape: r.Shape, Workflow: r.Workflow}, leadConfig()); err != nil {
		t.Fatal(err)
	}
}

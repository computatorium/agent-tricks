package core

import (
	"strings"
	"testing"
	"time"

	"agenttricks/internal/catalog"
)

func readinessPlan(parallel int, roles ...string) Plan {
	sel := catalog.Selection{ID: "m", Route: "r", Effort: "medium"}
	p := Plan{MaxParallel: parallel, Waves: 1, Root: Assignment{Node: Node{ID: "root", Role: "orchestrator"}, Model: sel}}
	for i, role := range roles {
		p.Nodes = append(p.Nodes, Assignment{Node: Node{ID: role + "-" + string(rune('1'+i)), Role: role, Owner: "root", Wave: 1}, Model: sel})
	}
	p.Delegated = len(roles)
	return p
}

func priced(route, id string) (Rate, bool) { return Rate{InputPerM: 2, OutputPerM: 10}, id == "m" }

func TestPreflightWarnings(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	full := Facts{Git: true, Host: "h", HostKnown: true, HostSelectsModel: true, HostSelectsEffort: true, Now: now}
	for _, tc := range []struct {
		name  string
		plan  Plan
		facts func(Facts) Facts
		want  string // code expected, "" for none
		fix   string
	}{
		{"all fine", readinessPlan(4, "builder"), func(f Facts) Facts { return f }, "", ""},
		{"not git with a writer", readinessPlan(4, "builder"), func(f Facts) Facts { f.Git = false; return f }, WarnNotGit, "git init"},
		{"not git, read-only team", readinessPlan(4, "reviewer"), func(f Facts) Facts { f.Git = false; return f }, "", ""},
		{"no model selection", readinessPlan(4, "builder"), func(f Facts) Facts { f.HostSelectsModel = false; return f }, WarnHostModel, ""},
		{"no effort selection", readinessPlan(4, "builder"), func(f Facts) Facts { f.HostSelectsEffort = false; return f }, WarnHostEffort, ""},
		{"unknown host says nothing", readinessPlan(4, "builder"), func(f Facts) Facts { f.HostKnown = false; f.HostSelectsModel = false; return f }, "", ""},
		{"parallel too low", readinessPlan(2, "builder", "builder", "builder"), func(f Facts) Facts { return f }, WarnParallel, "--max-parallel 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Preflight(tc.plan, tc.facts(full), Estimates{})
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("want no warnings, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Code != tc.want || got[0].Message == "" || !strings.Contains(got[0].Fix, tc.fix) {
				t.Fatalf("want one %s warning with fix containing %q, got %+v", tc.want, tc.fix, got)
			}
		})
	}
}

func TestRequiredParallel(t *testing.T) {
	if got := RequiredParallel(readinessPlan(1)); got != 1 {
		t.Fatalf("root only: %d", got)
	}
	if got := RequiredParallel(readinessPlan(9, "builder", "builder")); got != 3 {
		t.Fatalf("two workers in one wave: %d", got)
	}
}

func TestUsageLimitWarning(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	p := readinessPlan(8, "builder", "builder", "builder", "builder")
	est := estimateForTest(t, p, priced, nil)
	facts := Facts{Git: true, Now: now, Limit: &LimitWindow{Label: "5-hour", Used: 0.5, Resets: now.Add(90 * time.Minute), CapacityUSD: 4}}
	got := Preflight(p, facts, est)
	if len(got) != 1 || got[0].Code != WarnUsageLimit {
		t.Fatalf("want a usage limit warning, got %+v", got)
	}
	for _, want := range []string{"5-hour", "50% used", "1h30m"} {
		if !strings.Contains(got[0].Message, want) {
			t.Errorf("message %q lacks %q", got[0].Message, want)
		}
	}
	for _, want := range []string{"start after", "--agents", "--effort"} {
		if !strings.Contains(got[0].Fix, want) {
			t.Errorf("fix %q lacks %q", got[0].Fix, want)
		}
	}
	facts.Limit.CapacityUSD = 1000
	if got := Preflight(p, facts, est); len(got) != 0 {
		t.Fatalf("plenty left, got %+v", got)
	}
	facts.Limit = &LimitWindow{Label: "5-hour", Used: 0.95, Resets: now.Add(time.Hour)}
	if got := Preflight(p, facts, est); len(got) != 1 || !strings.Contains(got[0].Message, "95% used") {
		t.Fatalf("nearly spent window of unknown size must warn: %+v", got)
	}
	facts.Limit.Used = 0.5
	if got := Preflight(p, facts, est); len(got) != 0 {
		t.Fatalf("half used window of unknown size must not warn: %+v", got)
	}
	facts.Limit = nil
	if got := Preflight(p, facts, est); len(got) != 0 {
		t.Fatalf("no data must give no warning, got %+v", got)
	}
}

func estimateForTest(t *testing.T, plan Plan, price PriceFn, tokens *Tokens) Estimates {
	t.Helper()
	est, err := EstimatePlan(plan, price, tokens)
	if err != nil {
		t.Fatal(err)
	}
	return est
}

func TestBundledPlanningEstimates(t *testing.T) {
	model, err := defaults()
	if err != nil {
		t.Fatal(err)
	}
	if model.tokens(Assignment{}, nil) != model.Fallback {
		t.Fatal("unknown role should use the medium-effort fallback")
	}
	model.Speed.Input = 0
	if model.validate() == nil {
		t.Fatal("zero input speed must not reach the planner")
	}
}

func TestEstimatePlan(t *testing.T) {
	p := readinessPlan(8, "builder", "reviewer")
	p.Nodes[1].Wave = 2
	p.Nodes[1].Conditional = true
	p.Waves = 2
	est := estimateForTest(t, p, priced, nil)
	if !est.Estimated || len(est.Assignments) != 3 || est.CostUSD == nil || est.Seconds <= 0 {
		t.Fatalf("bad estimate %+v", est)
	}
	if est.ConditionalInputTokens == 0 || est.InputTokens != 120_000+250_000 {
		t.Fatalf("conditional session must stay out of the totals: %+v", est)
	}
	high := p
	high.Nodes = append([]Assignment(nil), p.Nodes...)
	high.Nodes[0].Model.Effort = "high"
	if estimateForTest(t, high, priced, nil).OutputTokens <= est.OutputTokens {
		t.Fatal("higher effort must cost more output tokens")
	}
	over := estimateForTest(t, p, priced, &Tokens{Input: 1000, Output: 100})
	if !over.Overridden || over.InputTokens != 2000 {
		t.Fatalf("override not applied: %+v", over)
	}
	none := estimateForTest(t, p, func(string, string) (Rate, bool) { return Rate{}, false }, nil)
	if none.CostUSD != nil || none.Unpriced != 2 {
		t.Fatalf("unknown price must give no total: %+v", none)
	}
}

func TestEstimateTimeFollowsWaves(t *testing.T) {
	one := readinessPlan(8, "builder", "builder")
	two := readinessPlan(2, "builder", "builder")
	two.Nodes[1].Wave, two.Waves = 2, 2
	if estimateForTest(t, two, priced, nil).Seconds <= estimateForTest(t, one, priced, nil).Seconds {
		t.Fatal("a lower parallel limit must lengthen the estimate")
	}
}

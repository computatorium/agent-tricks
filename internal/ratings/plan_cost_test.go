package ratings

import (
	"math"
	"strings"
	"testing"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/settings"
)

func TestQuotePlanCountsRootAndConditionalLanes(t *testing.T) {
	plan, err := core.Build(core.Request{
		Shape: "_", Workflow: "build", Task: "preserve byte offsets", Phases: []string{"review", "fix"},
	}, settings.Default())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := QuotePlan(plan, TokenUsage{Input: 10_000, Output: 2_000})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Usage.Requests != 1 || quote.Required.Sessions != plan.Delegated+1 || quote.Conditional.Sessions != plan.Conditional ||
		quote.Conditional.Sessions == 0 || quote.All.Sessions != len(plan.Nodes)+1 ||
		quote.All.TotalUSD == nil || !quote.Rows[0].Root || quote.Rows[0].Source == "" {
		t.Fatalf("invalid quote %+v", quote)
	}
	if *quote.All.TotalUSD != *quote.Required.TotalUSD+*quote.Conditional.TotalUSD {
		t.Fatalf("totals do not add up: %+v", quote)
	}
}

func TestQuotePlanPreservesDecimalBudgetBoundary(t *testing.T) {
	p := core.Plan{
		Root:  planAssignment("root", "builder", "openai", "gpt-6.2-sol", false, true),
		Nodes: []core.Assignment{planAssignment("reviewer-1", "reviewer", "openai", "gpt-6.2-sol", true, true)},
	}
	quote, err := QuotePlan(p, TokenUsage{Input: 100_000, Output: 10_000})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Required.TotalUSD == nil || quote.All.TotalUSD == nil || *quote.Required.TotalUSD != 0.30 || *quote.All.TotalUSD != 0.60 {
		t.Fatalf("decimal budget boundary rounded upward: %+v", quote)
	}
}

func TestQuotePlanGroupsRepeatedSessionsAndChargesCachedInputOnce(t *testing.T) {
	p := core.Plan{
		Root: planAssignment("root", "builder", "test", "test-model", false, true),
		Nodes: []core.Assignment{
			planAssignment("builder-1", "builder", "test", "test-model", false, true),
			planAssignment("builder-2", "builder", "test", "test-model", false, true),
			planAssignment("fixer-1", "fixer", "test", "test-model", true, true),
		},
	}
	input, cache, output := 8.0, 2.0, 4.0
	quote, err := quotePlan(p, TokenUsage{Input: 500_000, CacheRead: 250_000, Output: 250_000, Requests: 2}, []Price{
		{ID: "test-model", Route: "test", Input: &input, CacheRead: &cache, Output: &output},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(quote.Rows) != 3 || quote.Rows[1].Totals.Sessions != 2 || !quote.Rows[2].Conditional {
		t.Fatalf("role quote = %+v", quote.Rows)
	}
	if quote.Required.KnownUSD != 21 || quote.Conditional.KnownUSD != 7 || quote.All.KnownUSD != 28 {
		t.Fatalf("quoted totals = %+v", quote)
	}
}

func TestQuotePlanWithholdsTotalsForUnknownRates(t *testing.T) {
	p := core.Plan{
		Root: planAssignment("root", "builder", "current-session", "test-model", false, false),
		Nodes: []core.Assignment{
			planAssignment("reviewer-1", "reviewer", "test", "test-model", true, true),
		},
	}
	input, output := 8.0, 4.0
	quote, err := quotePlan(p, TokenUsage{Input: 500_000, CacheRead: 250_000, Output: 250_000}, []Price{
		{ID: "test-model", Route: "test", Input: &input, Output: &output},
	})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Required.TotalUSD != nil || quote.Conditional.TotalUSD != nil || quote.All.TotalUSD != nil ||
		quote.All.UnknownSessions != 2 || math.Abs(quote.All.KnownUSD-3) > 1e-12 {
		t.Fatalf("partial quote = %+v", quote)
	}
	var text strings.Builder
	if err := WritePlanCost(&text, quote); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"existing session", "2 unpriced", "cached input", "preflight estimate"} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("missing %q in quote output\n%s", want, &text)
		}
	}
}

func planAssignment(id, role, route, model string, conditional, fresh bool) core.Assignment {
	return core.Assignment{
		Node:  core.Node{ID: id, Role: role, Conditional: conditional, Fresh: fresh},
		Model: catalog.Selection{ID: model, Route: route},
	}
}

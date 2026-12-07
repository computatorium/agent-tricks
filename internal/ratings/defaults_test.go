package ratings

import (
	"testing"

	"agenttricks/internal/catalog"
)

func fixtureScore(model, version, effort string, score, cost float64) Score {
	c := cost
	return Score{Model: model, ModelVersion: version, Provider: "anthropic", Family: "x", Metric: codingIndex,
		Discipline: "coding", Score: score, Effort: effort, CostUSD: &c}
}

func TestRoleDefaultRanksFamiliesOnTheRoleMetric(t *testing.T) {
	scores := []Score{
		fixtureScore("Opus", "claude-opus-5-5", "high", 60, 10),
		fixtureScore("Sonnet", "claude-sonnet-5-5", "high", 55, 2),
		fixtureScore("Fable", "claude-fable-5-2", "high", 70, 40),
	}
	families := []string{"fable", "sonnet", "opus", "haiku"}
	// Judgement roles take the best score whatever it costs.
	got, ok := roleDefaultFrom(scores, "anthropic", "reviewer", families)
	if !ok || got.Family != "fable" || got.FamilyBasis != "from evidence: "+codingIndex {
		t.Fatalf("reviewer = %+v, %v", got, ok)
	}
	// Worker roles stay within twice the cheapest measured cost: only sonnet.
	got, ok = roleDefaultFrom(scores, "anthropic", "builder", families)
	if !ok || got.Family != "sonnet" {
		t.Fatalf("builder = %+v, %v; want sonnet within the cost bound", got, ok)
	}
}

func TestRoleDefaultFallsBackWithoutUsableEvidence(t *testing.T) {
	one := []Score{fixtureScore("Opus", "claude-opus-5-5", "high", 60, 10)}
	if _, ok := roleDefaultFrom(one, "anthropic", "builder", []string{"opus", "sonnet"}); ok {
		t.Error("one family of evidence decided a default")
	}
	if _, ok := roleDefaultFrom(nil, "anthropic", "builder", []string{"opus", "sonnet"}); ok {
		t.Error("no evidence decided a default")
	}
	if _, ok := roleDefaultFrom(one, "anthropic", "no-such-role", []string{"opus", "sonnet"}); ok {
		t.Error("an unmapped role decided a default")
	}
}

func TestRoleDefaultIsDeterministicAndPicksTheCheapestEqualEffort(t *testing.T) {
	scores := []Score{
		fixtureScore("Opus", "claude-opus-5-5", "max", 58, 12),
		fixtureScore("Opus", "claude-opus-5-5", "high", 57.5, 6),
		fixtureScore("Sonnet", "claude-sonnet-5-5", "high", 50, 3),
	}
	families := []string{"opus", "sonnet"}
	first, _ := roleDefaultFrom(scores, "anthropic", "reviewer", families)
	for range 20 {
		again, _ := roleDefaultFrom(scores, "anthropic", "reviewer", families)
		if again != first {
			t.Fatalf("default changed between runs: %+v then %+v", first, again)
		}
	}
	if first.Family != "opus" || first.Effort != catalog.EffortHigh {
		t.Errorf("default = %+v; want opus at high, within a point of max", first)
	}
}

func TestEveryProviderRoleDefaultNamesAKnownFamilyWithABasis(t *testing.T) {
	for _, m := range catalog.Models() {
		if m.Route != m.Provider || m.Provider == "cursor" {
			continue
		}
		for _, role := range catalog.Roles() {
			d, ok := catalog.DefaultFor(m.Provider, role)
			if !ok || d.Family == "" || d.FamilyBasis == "" {
				t.Errorf("%s %s: default %+v", m.Provider, role, d)
			}
		}
	}
}

func TestResolveReportsWhereTheDefaultCameFrom(t *testing.T) {
	sel, err := catalog.Resolve("builder", catalog.Options{Provider: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	if sel.DefaultBasis == "" {
		t.Error("a defaulted selection has no basis")
	}
	chosen, err := catalog.Resolve("builder", catalog.Options{Provider: "openai", Model: "sol@latest"})
	if err != nil {
		t.Fatal(err)
	}
	if chosen.DefaultBasis != "" {
		t.Errorf("an explicit model reports a default basis %q", chosen.DefaultBasis)
	}
}

func TestRoleDefaultUsesNewerComparableCodingMeasurements(t *testing.T) {
	curated := []Score{fixtureScore("Opus", "claude-opus-5-5", "high", 80, 1), fixtureScore("Sonnet", "claude-sonnet-5-5", "high", 70, 1)}
	for i := range curated {
		curated[i].Date = "2026-10-01"
	}
	scores := append([]Score(nil), curated...)
	for i, s := range curated {
		s.Metric = "Epoch SWE-bench Verified"
		s.RunDate = "2026-11-02"
		s.Score = 70 + float64(i)*20
		scores = append(scores, s)
	}
	for _, tc := range []struct{ date, family, metric string }{{"2026-09-01", "opus", codingIndex}, {"2026-11-02", "sonnet", "Epoch SWE-bench Verified"}} {
		scores[3].RunDate = tc.date
		got, ok := roleDefaultFrom(scores, "anthropic", "reviewer", []string{"opus", "sonnet"})
		if !ok || got.Family != tc.family || got.FamilyBasis != "from evidence: "+tc.metric {
			t.Errorf("date %s: %+v", tc.date, got)
		}
	}
}

func TestCheapestEffortIncludesMeasuredZero(t *testing.T) {
	scores := []Score{{Effort: "low", Score: 0}, {Effort: "high", Score: 0.5}}
	if got, ok := cheapestEffort(scores); !ok || got != "low" {
		t.Fatalf("cheapestEffort = %q, %v; want low, true", got, ok)
	}
}

package ratings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMetascoresUseCommonTestsAndPerDisciplineWeights(t *testing.T) {
	rows := []Score{
		{Provider: "a", Model: "one", Discipline: "coding", Metric: "build", Score: 100},
		{Provider: "a", Model: "one", Discipline: "coding", Metric: "fix", Score: 80},
		{Provider: "a", Model: "one", Discipline: "tools", Metric: "search", Score: 30},
		{Provider: "b", Model: "one", Discipline: "coding", Metric: "build", Score: 99},
	}
	for mode, want := range map[string]float64{"balanced": 60, "floor": 30, "mean": 70} {
		got, err := RankModels(rows, []string{"build", "fix", "search"}, "", "", "", "", mode)
		if err != nil || len(got) != 1 || got[0].Provider != "a" || got[0].Score != want {
			t.Fatalf("%s: %+v, %v", mode, got, err)
		}
	}
}

func TestMetascoresKeepVersionsAndEffortsSeparate(t *testing.T) {
	for _, tc := range []struct {
		label         string
		observations  int
		rankedVersion string
	}{
		{"GPT-5.5 (xhigh)", 2, ""},
		{"Claude Opus 4.8", 4, "claude-opus-4-8_max"},
	} {
		var out bytes.Buffer
		args := []string{"recommend", "general", "--model", tc.label, "--metric", "Epoch GPQA Diamond,Epoch MirrorCode", "--json"}
		if err := Command(args, &out); err != nil {
			t.Fatal(err)
		}
		var view scoreView
		if err := json.Unmarshal(out.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		var ranked []string
		for _, rank := range view.Ranking {
			ranked = append(ranked, rank.ModelVersion)
		}
		if len(view.Measurements) != tc.observations || strings.Join(ranked, ",") != tc.rankedVersion {
			t.Fatalf("%s: cross-configuration comparison: %+v", tc.label, view)
		}
		for _, observation := range view.Measurements {
			if observation.ModelVersion != tc.rankedVersion && len(view.Missing[observation.configurationLabel()]) != 1 {
				t.Fatalf("%s: missing coverage lost %s", tc.label, observation.ModelVersion)
			}
		}
	}

	rows := []Score{
		{Provider: "test", Model: "Same label", ModelVersion: "same-version", Effort: "high", Discipline: "coding", Metric: "build", Score: 99},
		{Provider: "test", Model: "Same label", ModelVersion: "same-version", Effort: "max", Discipline: "coding", Metric: "build", Score: 90},
		{Provider: "test", Model: "Same label", ModelVersion: "same-version", Effort: "max", Discipline: "coding", Metric: "review", Score: 80},
	}
	ranks, err := RankModels(rows, []string{"build", "review"}, "", "", "", "", "balanced")
	if err != nil || len(ranks) != 1 || ranks[0].Score != 85 || !reflect.DeepEqual(ranks[0].Efforts, []string{"max"}) {
		t.Fatalf("comparison mixed explicit efforts: %+v, %v", ranks, err)
	}
	attachBindings(ranks, []ladderEntry{
		{Price: Price{Route: "partial", ID: "model"}, Benchmarks: rows[:2]},
		{Price: Price{Route: "full", ID: "model"}, Benchmarks: rows},
	})
	if !reflect.DeepEqual(ranks[0].Bindings, []Binding{{Selector: "full/model"}}) {
		t.Fatalf("advertised a route with incomplete evidence: %+v", ranks[0].Bindings)
	}
}

func TestWorkflowRecommendationBindsPublishedEffortVariant(t *testing.T) {
	var out bytes.Buffer
	if err := Command([]string{"recommend", "build", "--max-cost", "1", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var view scoreView
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Ranking) != 1 {
		t.Fatalf("unexpected budget ranking: %+v", view.Ranking)
	}
	best := view.Ranking[0]
	if best.ModelVersion != "gpt-6.2-sol" || !reflect.DeepEqual(best.Efforts, []string{"xhigh"}) ||
		len(best.Bindings) == 0 || best.Bindings[0].Selector != "openai/gpt-6.2-sol" {
		t.Fatalf("missing direct route for measured configuration: %+v", best)
	}
}

func TestMissingVersusZeroAndIncompleteCoverage(t *testing.T) {
	row := `{"model":"Sample","provider":"local","family":"test","generation":"1","discipline":"coding","metric":"Fixture","source":"https://example.com/report","as_of":"2026-11-17"}`
	path := filepath.Join(t.TempDir(), "scores.json")
	if err := os.WriteFile(path, []byte("["+row+"]"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Fatal("accepted missing benchmark score")
	}
	row = strings.Replace(row, `"model":`, `"score":0,"model":`, 1)
	if err := os.WriteFile(path, []byte("["+row+"]"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := Command([]string{"scores", "--source", path, "--meta", "balanced", "--metric", "Fixture", "--metric", "Other", "--json"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var view scoreView
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Ranking) != 0 || !reflect.DeepEqual(view.Missing["local/Sample"], []string{"Other"}) || len(view.Measurements) != 1 || view.Measurements[0].Score != 0 || view.Measurements[0].CostUSD != nil {
		t.Fatalf("missing observations misrepresented: %+v", view)
	}
}

func TestWorkflowRecommendationReportsMeasuredCostAndReviewProxy(t *testing.T) {
	var out bytes.Buffer
	if err := Command([]string{"recommend", "review", "--max-cost", "2", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	var view scoreView
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Ranking) == 0 || len(view.Excluded) == 0 || !strings.Contains(view.Relation, "proxy") {
		t.Fatal(view)
	}
	for _, r := range view.Measurements {
		if r.CostUSD == nil || *r.CostUSD > 2 || r.Metric != codingIndex || r.Harness == "" || r.Effort == "" {
			t.Fatalf("unqualified result: %+v", r)
		}
	}
}

func TestRawBudgetAppliesPerObservation(t *testing.T) {
	var out bytes.Buffer
	err := Command([]string{"scores", "--provider", "openai", "--max-cost", "2", "--json"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var got scoreView
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, r := range got.Measurements {
		if r.CostUSD == nil || *r.CostUSD > 2 {
			t.Fatalf("unqualified observation: %+v", r)
		}
	}
	if len(got.Measurements) == 0 {
		t.Fatal("no individually qualifying observation retained")
	}
}

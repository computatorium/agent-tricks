package core

import (
	"strings"
	"testing"
)

func TestRecommendPicksFromTaskAndProject(t *testing.T) {
	git := Project{Files: 10, Languages: []string{"go"}, Git: true, Checks: true}
	for _, c := range []struct {
		name        string
		task, given string
		project     Project
		shape, flow string
		reasonHas   []string
		reasonLacks []string
	}{
		{"feature in a small repository", "Add a retry flag", "", git, ".x2", "build", []string{"small go project"}, []string{"not a Git"}},
		{"review", "Review the parser", "", git, ".x2", "review", []string{"reads and reports"}, nil},
		{"security", "security pass on the auth code", "", git, ".x2", "security", nil, nil},
		{"compare", "Compare the two cache designs", "", git, ".x2", "review", nil, nil},
		{"fix", "Fix the crash on empty input", "", git, ".x1", "fix", nil, nil},
		{"build then review", "Add spans and review them", "", Project{Files: 600, Git: true, Checks: true}, "2x3", "build+review", []string{"large"}, nil},
		{"medium project", "Add a retry flag", "", Project{Files: 80, Git: true, Checks: true}, ".x3", "build", []string{"medium"}, nil},
		{"many parts raise the size", "add a flag, add a command, add a hook", "", Project{Files: 10, Git: true, Checks: true}, ".x3", "build", nil, nil},
		{"no git means one writer", "Add a retry flag", "", Project{Files: 10}, ".x1", "build", []string{"not a Git repository", "--check COMMAND"}, nil},
		{"review alias", "Change code", "reviewers", Project{}, ".x2", "reviewers", []string{"reviewer"}, []string{"not a Git", "--check"}},
		{"named audit", "Inspect code", "audit", Project{}, ".x2", "audit", []string{"reviewer"}, []string{"not a Git", "--check"}},
		{"several readers", "Inspect code", "grade,security", Project{}, "2x1", "grade,security", []string{"lead"}, []string{"not a Git", "--check"}},
		{"named workflow keeps only the shape", "Review the parser", "build", git, ".x2", "build", nil, nil},
		{"no git leaves readers alone", "Review the parser", "", Project{Files: 10}, ".x2", "review", nil, []string{"not a Git"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := (Request{Task: c.task, Workflow: c.given}).Recommend(c.project)
			if got.Shape != c.shape || got.Workflow != c.flow {
				t.Fatalf("Recommend = %s %s, want %s %s", got.Shape, got.Workflow, c.shape, c.flow)
			}
			for _, want := range c.reasonHas {
				if !strings.Contains(got.Reason, want) {
					t.Errorf("reason %q lacks %q", got.Reason, want)
				}
			}
			for _, bad := range c.reasonLacks {
				if strings.Contains(got.Reason, bad) {
					t.Errorf("reason %q has %q", got.Reason, bad)
				}
			}
		})
	}
}

func TestEveryRecommendationBuildsAPlan(t *testing.T) {
	for _, rule := range recommendationRules {
		for _, shape := range rule.shapes {
			works, err := ParseLeadWorkflows(rule.workflow, nil)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := ParseShape(shape)
			if err != nil {
				t.Fatalf("%s shape %s: %v", rule.name, shape, err)
			}
			if len(works) > 1 && leadCount(parsed.Fields) != len(works) {
				t.Errorf("%s: shape %s has %d leads for %d workflows", rule.name, shape, leadCount(parsed.Fields), len(works))
			}
			options := teamOptions{repairs: 1, parallel: 8, mode: string(CountEach), limit: maxDelegatedSessions}
			if _, _, err := options.assignWork(parsed, works); err != nil {
				t.Errorf("%s %s: %v", rule.name, shape, err)
			}
		}
	}
}

func TestReadOnlyRecommendationDoesNotNeedIsolatedWriters(t *testing.T) {
	r := (Request{ReadOnly: true, Task: "Build a service"}).Recommend(Project{})
	if r.Shape != ".x2" || strings.Contains(r.Reason, "writer") || strings.Contains(r.Reason, "--check") {
		t.Fatalf("read-only recommendation: %+v", r)
	}
}

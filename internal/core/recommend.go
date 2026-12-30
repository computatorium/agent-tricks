package core

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"agenttricks/internal/settings"
)

// Project is what the recommendation knows about the directory.
type Project struct {
	Files     int      // source files, counted up to a cap
	Languages []string // most common first
	Git       bool
	Checks    bool // a test or check command can be found
}

// Size classes: a project's size picks a column of recommendationRules.
type projectSize int

const (
	sizeSmall projectSize = iota
	sizeMedium
	sizeLarge
)

const (
	mediumProjectFiles = 50
	largeProjectFiles  = 500
	manyPartsTask      = 3 // separate asks in one task that raise the size by one
)

func sizeOf(files int) projectSize {
	switch {
	case files >= largeProjectFiles:
		return sizeLarge
	case files >= mediumProjectFiles:
		return sizeMedium
	}
	return sizeSmall
}

// recommendationRule is one row of the table that picks a workflow and shape.
// The first row whose keywords appear in the task wins; the last row has none
// and matches every task.
type recommendationRule struct {
	name     string
	keywords []string
	workflow string
	shapes   [3]string // by project size
	why      string
}

var recommendationRules = []recommendationRule{
	{"build then review", []string{"and review", "then review", "with review", "and check it", "and test it"}, "build+review", [3]string{"2x2", "2x2", "2x3"},
		"the task asks for the work and a check of it, so builders go first and reviewers read what they made"},
	{"security", []string{"security", "vulnerab", "cve", "exploit", "threat"}, "security", [3]string{".x2", ".x3", "2x2"},
		"a security question is read-only work for independent reviewers"},
	{"review", []string{"review", "audit", "critique", "inspect", "look over", "investigate", "compare", "survey", "find out", "how does", "why does"}, "review", [3]string{".x2", ".x3", "2x3"},
		"each reviewer reads and reports independently"},
	{"fix", []string{"fix", "bug", "crash", "regression", "broken", "failing", "error"}, "fix", [3]string{".x1", ".x1", ".x2"},
		"a fix is one small change at a time, so few writers touch the code"},
	{"refactor", []string{"refactor", "rename", "migrate", "rewrite", "restructure"}, "refactor", [3]string{".x2", "2x2", "2x3"},
		"a wide change splits by area, each lead with its own builders"},
	{"build", nil, "build", [3]string{".x2", ".x3", "2x3"},
		"builders can work on separate parts of the change in parallel"},
}

// Recommendation is a shape and workflow for a task, with the reason.
type Recommendation struct {
	Shape    string `json:"shape"`
	Workflow string `json:"workflow"`
	Reason   string `json:"reason"`
	Accept   string `json:"accept,omitempty"` // the command that accepts it
}

var partSplitter = regexp.MustCompile(`(?i)\s+and\s+|[;\n]|,\s`)

// Recommend picks a shape and workflow from the task text and the project;
// with a workflow given it recommends only the shape for that workflow.
// The rules are recommendationRules, the project's size, and two facts that
// limit writers: no Git repository means one writer, since writers cannot be
// isolated, and no checks means the reason says how to add one.
func (req Request) Recommend(project Project) Recommendation {
	rule := pickRule(strings.ToLower(req.Task), req.Workflow)
	workflow := cmp.Or(req.Workflow, rule.workflow)
	names := WorkflowNames(workflow)
	writes := !req.ReadOnly && slices.ContainsFunc(names, func(name string) bool {
		return traits[shapeWorkflowRole(name)].writes != writesNothing
	})
	size := sizeOf(project.Files)
	if len(partSplitter.Split(req.Task, -1)) >= manyPartsTask && size < sizeLarge {
		size++
	}
	shape, reason := rule.shapes[size], rule.why
	if req.ReadOnly {
		reason = "the team can inspect separate parts of the project without writing"
	}
	if len(names) > 1 && workflow != rule.workflow {
		shape = fmt.Sprintf("%dx1", len(names))
		reason = "each requested workflow gets one lead and one delegate"
	}
	if writes && !project.Git {
		if len(names) == 1 {
			shape = ".x1"
			reason = "one writer avoids conflicting changes because this directory is not a Git repository"
		} else {
			shape = fmt.Sprintf("%dx1", len(names))
			reason = "each workflow gets one delegate. This directory is not a Git repository, so writers cannot be isolated"
		}
	}
	if project.Files > 0 {
		reason = fmt.Sprintf("for %s, %s", projectSummary(project, size), reason)
	}
	reason += "."
	if writes && !project.Checks {
		reason += " Add --check COMMAND to verify the result."
	}
	return Recommendation{Shape: shape, Workflow: workflow, Reason: reason}
}

// pickRule is the first rule whose keywords appear in the task. When the user
// already named a workflow, the rule for that workflow is used instead, so only
// the shape is recommended.
func pickRule(task, workflow string) recommendationRule {
	fallback := recommendationRules[len(recommendationRules)-1]
	workflow = settings.WorkflowName(workflow)
	if workflow != "" {
		role := shapeWorkflowRole(workflow)
		switch role {
		case "reviewer":
			if workflow != "security" {
				workflow = "review"
			}
		case "integrator":
			fallback.why = "integrators combine revisions into a candidate for review"
		case "coordinator", "orchestrator":
			fallback.why = "leads split the task and coordinate the work"
		}
	}
	for _, candidate := range recommendationRules {
		switch {
		case workflow != "" && candidate.workflow == workflow:
			return candidate
		case workflow == "" && containsAny(task, candidate.keywords):
			return candidate
		}
	}
	return fallback
}

func projectSummary(project Project, size projectSize) string {
	names := [...]string{"small", "medium", "large"}
	text := fmt.Sprintf("a %s project (%d files)", names[size], project.Files)
	if len(project.Languages) > 0 {
		text = fmt.Sprintf("a %s %s project (%d files)", names[size], strings.Join(project.Languages[:min(2, len(project.Languages))], "/"), project.Files)
	}
	return text
}

func containsAny(text string, words []string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

package core

import (
	"fmt"
	"regexp"
	"strings"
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
	writes   bool      // the workflow edits files
	why      string
}

var recommendationRules = []recommendationRule{
	{"build then review", []string{"and review", "then review", "with review", "and check it", "and test it"}, "build+review", [3]string{"2x2", "2x2", "2x3"}, true,
		"the task asks for the work and a check of it, so builders go first and reviewers read what they made"},
	{"security", []string{"security", "vulnerab", "cve", "exploit", "threat"}, "security", [3]string{".x2", ".x3", "2x2"}, false,
		"a security question is read-only work for independent reviewers"},
	{"review", []string{"review", "audit", "critique", "inspect", "look over"}, "review", [3]string{".x2", ".x3", "2x3"}, false,
		"a review reads and reports, so independent reviewers do it without writing"},
	{"research", []string{"research", "investigate", "compare", "survey", "find out", "how does", "why does"}, "research", [3]string{".x2", ".x3", ".x4"}, false,
		"a question needs evidence from several sources, gathered side by side"},
	{"fix", []string{"fix", "bug", "crash", "regression", "broken", "failing", "error"}, "fix", [3]string{".x1", ".x1", ".x2"}, true,
		"a fix is one small change at a time, so few writers touch the code"},
	{"refactor", []string{"refactor", "rename", "migrate", "rewrite", "restructure"}, "refactor", [3]string{".x2", "2x2", "2x3"}, true,
		"a wide change splits by area, each lead with its own builders"},
	{"build", nil, "build", [3]string{".x2", ".x3", "2x3"}, true,
		"new behavior is built by parallel builders, each with a distinct scope"},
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
func Recommend(task string, project Project, workflow string) Recommendation {
	rule := pickRule(strings.ToLower(task), workflow)
	size := sizeOf(project.Files)
	if len(partSplitter.Split(task, -1)) >= manyPartsTask && size < sizeLarge {
		size++
	}
	shape := rule.shapes[size]
	reason := rule.why
	if rule.writes && !project.Git {
		shape = ".x1"
		if strings.Contains(rule.workflow, "+") {
			shape = "2x1"
		}
		reason += "; this directory is not a Git repository, so writers cannot be isolated and the team stays small"
	}
	reason += fmt.Sprintf("; %s", projectSummary(project, size))
	if rule.writes && !project.Checks {
		reason += "; no test or check command was found, so add --check COMMAND to gate acceptance"
	}
	return Recommendation{Shape: shape, Workflow: rule.workflow, Reason: reason}
}

// pickRule is the first rule whose keywords appear in the task. When the user
// already named a workflow, the rule for that workflow is used instead, so only
// the shape is recommended.
func pickRule(task, workflow string) recommendationRule {
	fallback := recommendationRules[len(recommendationRules)-1]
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

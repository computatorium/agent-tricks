package core

import (
	"slices"
	"strings"

	"agenttricks/internal/prompts"
)

// sharedPromptKeys are the keys every assignment of the plan may use: with
// leads that do different work, each lead's workflow adds its own key.
func (p Plan) sharedPromptKeys() []string {
	keys := []string{"feature.task"}
	workflows := p.Workflows
	if len(workflows) == 0 {
		workflows = []string{p.Workflow}
	}
	for _, workflow := range workflows {
		if key := prompts.WorkflowKey(workflow); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if p.Language != "" {
		keys = append(keys, prompts.LanguageKey(p.Language))
	}
	return keys
}

// assignmentPromptKeys narrow sharedPromptKeys to the workflow of the
// assignment's own lead.
func (p Plan) assignmentPromptKeys(a Assignment) []string {
	if a.Workflow == "" {
		return p.sharedPromptKeys()
	}
	keys := []string{"feature.task", prompts.WorkflowKey(a.Workflow)}
	if p.Language != "" {
		keys = append(keys, prompts.LanguageKey(p.Language))
	}
	return keys
}

func (p Plan) reviewPromptKey() string {
	if ReviewMode(p.Mode) == ReviewAdversarial {
		return "review.adversarial"
	}
	return "review.constructive"
}

// direction returns the plan's text for key, falling back to the built-in text
// when a hand-built prompt set lacks it.
func (p Plan) direction(key string) prompts.Entry {
	if entry := p.Prompts.Get(key); entry.Text != "" {
		return entry
	}
	return prompts.Set(nil).Get(key)
}

// guidanceKeys are the selected keys listed as assignment guidance. Frame keys
// are the export's own wording and are printed where they belong.
func guidanceKeys(selected prompts.Set) []string {
	var keys []string
	for _, key := range selected.Keys() {
		if !strings.HasPrefix(key, "frame.") {
			keys = append(keys, key)
		}
	}
	return keys
}

func (p Plan) selectPrompts(source prompts.Set) prompts.Set {
	selected := make(prompts.Set)
	add := func(key string) {
		if entry := source.Get(key); entry.Text != "" {
			selected[key] = entry
		}
	}
	for _, key := range p.sharedPromptKeys() {
		add(key)
	}
	if len(p.Nodes) > 0 {
		add("function.delegate")
	}
	// The export's own wording travels with the plan only when the user
	// changed it; direction falls back to the built-in text.
	addFrame := func(key string) {
		if entry := source.Get(key); entry.Text != "" && entry.Source != "built-in" {
			selected[key] = entry
		}
	}
	addFrame("frame.execution")
	addFrame("frame.conditional")
	addFrame("frame.research-evidence")
	addFrame("frame.root-reviewer")
	seenRoles := make(map[string]bool)
	addAssignment := func(a Assignment) {
		if !seenRoles[a.Role] {
			add("role." + a.Role)
			seenRoles[a.Role] = true
		}
		if a.Role == "reviewer" {
			add("function.review-session")
			add(p.reviewPromptKey())
		}
		if a.Phase == "direct-fix" {
			add("function.direct-fix")
		}
		if a.Phase == "re-review" || a.Phase == "integration-review" {
			add("function.rereview")
		}
	}
	addAssignment(p.Root)
	for _, a := range p.Nodes {
		addAssignment(a)
	}
	return selected
}

func writeDirection(b *strings.Builder, entry prompts.Entry) {
	if entry.Text == "" {
		return
	}
	b.WriteString(entry.Text)
	if !strings.HasSuffix(entry.Text, "\n") {
		b.WriteString("\n")
	}
}

func writeParagraph(b *strings.Builder, entry prompts.Entry) {
	if entry.Text != "" {
		b.WriteString(strings.TrimRight(entry.Text, "\n") + "\n\n")
	}
}

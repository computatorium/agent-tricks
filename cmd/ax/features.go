package main

import (
	"agenttricks/internal/failure"
	"fmt"
	"maps"
	"slices"

	"agenttricks/internal/catalog"
	"agenttricks/internal/host"
	"agenttricks/internal/project"
	"agenttricks/internal/settings"
)

// hostOperations are the per-harness switches, harness.NAME.OPERATION.
var hostOperations = []string{"plan", "run", "expand", "install", "native"}

// phases are the workflow phases that can be switched off.
var phases = []string{"review", "fix", "re-review", "integrate", "integration-review"}

// featureSet lists every feature switch and whether it is on. The command
// switches come from the command table, so a new command or subcommand shows
// up here without a second list.
func (a app) featureSet() map[string]bool {
	features := map[string]bool{}
	add := func(key string) { features[key] = a.cfg.Enabled(key) }
	for _, c := range a.env.table {
		if name := c.gateName(nil); name != "" {
			add(name)
		}
		if c.gate == gateWord {
			for _, sub := range c.subs {
				add(c.name + "." + sub)
			}
		}
	}
	for _, r := range catalog.Roles() {
		add("role." + r)
	}
	for _, p := range phases {
		add("phase." + p)
	}
	for _, recipe := range project.RecipeList() {
		add("workflow." + recipe.Name)
	}
	for _, h := range host.List() {
		add("install." + h.Name)
		add("harness." + h.Name)
		for _, op := range hostOperations {
			add("harness." + h.Name + "." + op)
		}
	}
	// Switches already stored stay listed, so an old one can still be turned back on.
	for k := range a.cfg.Features {
		add(k)
	}
	return features
}

// checkFeature rejects a name that is no feature switch, so a typo does not
// silently write a setting that does nothing.
func (a app) checkFeature(name string) error {
	if c := findIn(a.env.table, name); c != nil && c.gate == gateNone {
		return failure.New(fmt.Sprintf("cannot switch ax %s", name), "it is always available and has no switch").Misuse().WithHint("ax features")
	}
	features := a.featureSet()
	if _, ok := features[settings.WorkflowName(name)]; ok {
		return nil
	}
	if rest, ok := cutWorkflow(name); ok {
		if _, ok := features["workflow."+settings.WorkflowName(rest)]; ok {
			return nil
		}
	}
	if _, ok := features[name]; ok {
		return nil
	}
	e := failure.New(fmt.Sprintf("unknown feature %q", name), "no feature switch has that name").Misuse()
	if near := failure.Nearest(name, slices.Collect(maps.Keys(features))); near != "" {
		return e.WithHint("%s is the nearest; ax features lists the switches", near)
	}
	return e.WithHint("ax features")
}

func cutWorkflow(name string) (string, bool) {
	const prefix = "workflow."
	if len(name) > len(prefix) && name[:len(prefix)] == prefix {
		return name[len(prefix):], true
	}
	return "", false
}

func (a app) features() error {
	features := a.featureSet()
	if a.o.has("json") {
		return a.writeJSON(features)
	}
	rows := make([][]string, 0, len(features))
	for _, k := range slices.Sorted(maps.Keys(features)) {
		status := "on"
		if !features[k] {
			status = "off"
		}
		rows = append(rows, []string{k, status})
	}
	a.ui.Table(nil, rows)
	return a.ui.Err()
}

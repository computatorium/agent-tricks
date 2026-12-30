package main

import (
	"agenttricks/internal/core"
	"agenttricks/internal/planning"
)

func (a app) acceptPlan(cmd string, rec *core.Recommendation, task string, checks []string) {
	command := "ax " + a.acceptCommand(cmd) + " " + rec.Shape + " " + rec.Workflow
	command += " --project " + planning.Quote(a.dir)
	if a.env != nil {
		if a.env.host != "" {
			command += " --host " + planning.Quote(a.env.host)
		}
		if a.env.profile != "" {
			command += " --profile " + planning.Quote(a.env.profile)
		}
	}
	destination := findIn(a.env.table, a.acceptCommand(cmd))
	for _, spec := range destination.flags {
		switch spec.name {
		case "check", "shape", "workflow", "goal":
			continue // already represented by the resolved shape, checks and task
		}
		for _, value := range a.o.values[spec.name] {
			command += " --" + spec.name
			if spec.value != "" {
				command += " " + planning.Quote(value)
			}
		}
	}
	for _, check := range checks {
		command += " --check " + planning.Quote(check)
	}
	rec.Accept = command + " -- " + planning.Quote(task)
}

// acceptCommand is the command that carries a recommendation out: plan
// recommends what ax run would do; an export stays an export.
func (a app) acceptCommand(cmd string) string {
	if cmd == "expand" || a.o.has("existing-session") {
		return "expand"
	}
	return "run"
}

package workflow

import (
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/record"
)

// progress is the saved state of every assignment, taken from the sessions that
// finished. The run record carries it, so ax progress and ax resume describe an
// interrupted run the same way they describe an exported plan.
func (x *execution) progress(nodes []core.Assignment, now time.Time) map[string]record.Step {
	steps := make(map[string]record.Step, len(nodes))
	for _, a := range nodes {
		step := record.Step{State: record.StepPending, Updated: now}
		if s, ok := x.cp.Sessions[a.ID]; ok {
			step.State = record.StepDone
			if s.Skipped {
				step.State = record.StepSkipped
			}
		}
		steps[a.ID] = step
	}
	return steps
}

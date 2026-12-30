package workflow

import (
	"context"
	"fmt"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/record"
)

// Publish once per wave, before handing work to the harness. Checkpoints
// remain the authority for which assignments a resumed run may reuse.
func (x *execution) startWave(ctx context.Context, batch []core.Assignment, fresh []int) error {
	now := time.Now()
	x.run.Progress = x.progress(now)
	for _, i := range fresh {
		x.run.Progress[batch[i].ID] = record.Step{State: record.StepRunning, Updated: now}
	}
	if err := x.store.Save(ctx, *x.run); err != nil {
		return fmt.Errorf("record wave progress: %w", err)
	}
	return nil
}

func (x *execution) failStep(id string) {
	x.run.Progress[id] = record.Step{State: record.StepFailed, Updated: time.Now()}
}

func (x *execution) progress(now time.Time) map[string]record.Step {
	steps := make(map[string]record.Step, len(x.plan.Nodes)+1)
	add := func(id string) {
		state := record.StepPending
		if s, ok := x.cp.Sessions[id]; ok {
			state = record.StepDone
			if s.Skipped {
				state = record.StepSkipped
			}
		} else if x.run.Progress[id].State == record.StepFailed {
			state = record.StepFailed
		}
		step := x.run.Progress[id]
		if step.State != state {
			step.State, step.Updated = state, now
		}
		steps[id] = step
	}
	add(x.plan.Root.ID)
	for _, a := range x.plan.Nodes {
		add(a.ID)
	}
	return steps
}

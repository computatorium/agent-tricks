package record

import (
	"context"
	"fmt"
	"slices"
	"time"

	"agenttricks/internal/enum"
)

// StepState is where one assignment of a plan stands.
type StepState string

const (
	StepPending StepState = "pending"
	StepRunning StepState = "running"
	StepDone    StepState = "done"
	StepFailed  StepState = "failed"
	StepSkipped StepState = "skipped"
)

// StatusExported marks a run whose plan was handed to a lead inside a harness:
// ax does not execute it, the lead reports its progress.
const StatusExported = "exported"

// StepStates lists the states in the order a step passes through them.
func StepStates() []StepState {
	return []StepState{StepPending, StepRunning, StepDone, StepFailed, StepSkipped}
}

// ParseStepState reads a state; the error lists the valid ones.
func ParseStepState(text string) (StepState, error) {
	return enum.Parse("progress state", text, StepStates())
}

// Finished says the step needs no more work.
func (s StepState) Finished() bool { return s == StepDone || s == StepSkipped }

// Step is the saved state of one assignment: the harness session that ran it,
// when the harness gave one, so a later session can continue it.
type Step struct {
	State   StepState
	Session string    `json:",omitempty"`
	Updated time.Time `json:",omitempty"`
}

// Remaining lists, in plan order, the assignments that still need work. An
// assignment with no saved step has not started.
func (r Run) Remaining(order []string) []string {
	var left []string
	for _, id := range order {
		if !r.Progress[id].State.Finished() {
			left = append(left, id)
		}
	}
	return left
}

// Continuable lists, in plan order, the unfinished assignments that have a saved
// session to continue.
func (r Run) Continuable(order []string) []string {
	return slices.DeleteFunc(r.Remaining(order), func(id string) bool { return r.Progress[id].Session == "" })
}

// RecordStep saves one assignment's state and session. An empty session keeps
// the one already saved. When the plan lists order and every assignment is
// finished, an exported run becomes completed.
func (s Store) RecordStep(ctx context.Context, runID, assignment string, state StepState, session string, order []string, now time.Time) error {
	return s.UpdateContext(ctx, func(st *State) error {
		i := slices.IndexFunc(st.Runs, func(r Run) bool { return r.ID == runID })
		if i < 0 {
			return fmt.Errorf("unknown run %q", runID)
		}
		r := &st.Runs[i]
		if !slices.Contains(order, assignment) {
			return fmt.Errorf("run %s has no assignment %q (it has %v)", runID, assignment, order)
		}
		step := r.Progress[assignment]
		step.State, step.Updated = state, now
		if session != "" {
			step.Session = session
		}
		if r.Progress == nil {
			r.Progress = make(map[string]Step)
		}
		r.Progress[assignment] = step
		if r.Status == StatusExported && len(r.Remaining(order)) == 0 {
			r.Status = "completed"
		}
		return nil
	})
}

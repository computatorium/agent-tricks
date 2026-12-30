package workflow

import (
	"context"
	"errors"
	"io"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
)

func TestLiveProgressAndFailedCall(t *testing.T) {
	store, opts := workflowFixture(t)
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "review", Task: "review a fixture"})
	run := record.Run{ID: "live", Host: opts.Host}
	modelError := errors.New("model unavailable")
	call := func(_ context.Context, _ host.Request, _, _ io.Writer) error {
		state, err := store.Read()
		if err != nil {
			return err
		}
		saved, err := state.Find("live")
		if err != nil {
			return err
		}
		if saved.Progress[plan.Root.ID].State != record.StepRunning {
			t.Errorf("running snapshot = %+v", saved.Progress)
		}
		return modelError
	}
	err := execute(t.Context(), plan, store, &run, opts, call)
	if err == nil || run.Progress[plan.Root.ID].State != record.StepFailed {
		t.Fatalf("failed snapshot = %+v, err = %v", run.Progress, err)
	}
}

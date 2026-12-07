package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/filelock"
	"agenttricks/internal/record"
	"agenttricks/internal/workflow"
)

func TestResumeOfALiveRunFailsFast(t *testing.T) {
	call := testCLI(t)
	store, err := record.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := json.Marshal(core.Plan{Root: core.Assignment{Node: core.Node{ID: "root", Role: "orchestrator"}}})
	if err != nil {
		t.Fatal(err)
	}
	run := record.Run{ID: record.ID(), Host: "codex", Task: "t", Started: time.Now().UTC(), Status: "running", Plan: plan}
	if err := store.Save(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(workflow.LockPath(store, run.ID)), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := filelock.TryAcquire(workflow.LockPath(store, run.ID))
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("advisory locking unavailable on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	done := make(chan error, 1)
	go func() { _, err := call("resume", run.ID); done <- err }()
	select {
	case err := <-done:
		for _, want := range []string{"running in another process", "ax progress " + run.ID} {
			if err == nil || !strings.Contains(said(err), want) {
				t.Errorf("resume of a live run: %v, want %q", err, want)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resume of a live run blocked on its lock")
	}
}

package activity

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"
)

// The step and run words below are the ones internal/record writes. This package
// does not import record, which would pull the catalog and model data
// into the hook path; a test pins them to record's constants.
const (
	stepDone    = "done"
	stepSkipped = "skipped"
	stepRunning = "running"
	stepFailed  = "failed"
)

// Assignment keeps enough of the saved plan to identify a delegate and
// its status without loading prompts, check output or session content.
type Assignment struct {
	ID, Role, Owner string
	Wave            int
	Model           struct{ ID, Provider, Effort string }
	State           string `json:"-"`
}

// stateHeader is the part of state.json the overview needs. state.json can be
// megabytes of contexts and plans, and decoding into this struct skips them
// without keeping them.
type stateHeader struct {
	Project string
	Runs    []runRecord
}

type runRecord struct {
	ID, Host, Status, Task, Error string
	Started                       time.Time
	Duration                      time.Duration
	Plan                          *struct {
		Root     Assignment
		Nodes    []Assignment
		Workflow string
		LegacyID string `json:"research_id"`
	}
	Progress map[string]struct {
		State   string
		Updated time.Time
	}
}

// projectRuns is what one state.json yielded, kept until the file changes.
type projectRuns struct {
	info    os.FileInfo // the state file it was decoded from
	project string
	runs    []Run
	notes   []string
}

func decodeProject(path string) (*projectRuns, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	var header stateHeader
	if err := json.NewDecoder(file).Decode(&header); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	out := &projectRuns{project: header.Project}
	for _, record := range header.Runs {
		// Retired plans are still available in history but cannot resume.
		if p := record.Plan; p != nil && (p.LegacyID != "" || p.Workflow == "research") {
			continue
		}
		run, ok := record.run(header.Project)
		if !ok {
			out.notes = append(out.notes, fmt.Sprintf("run %s has the unknown status %q", record.ID, record.Status))
			continue
		}
		out.runs = append(out.runs, run)
	}
	return out, nil
}

func (r runRecord) run(project string) (Run, bool) {
	state, err := ParseRunState(r.Status)
	if err != nil {
		return Run{}, false
	}
	run := Run{ID: r.ID, Project: project, Task: r.Task, Host: r.Host, State: state, Started: r.Started, Error: r.Error}
	run.Updated = r.Started.Add(r.Duration)
	ids := map[string]bool{}
	if r.Plan != nil {
		run.Assignments = make([]Assignment, 0, 1+len(r.Plan.Nodes))
		add := func(a Assignment) {
			if a.ID == "" || ids[a.ID] {
				return
			}
			ids[a.ID] = true
			a.State = cmp.Or(r.Progress[a.ID].State, "pending")
			run.Assignments = append(run.Assignments, a)
		}
		add(r.Plan.Root)
		for _, a := range r.Plan.Nodes {
			add(a)
		}
		slices.SortStableFunc(run.Assignments, func(a, b Assignment) int { return cmp.Compare(a.Wave, b.Wave) })
	}
	for id, step := range r.Progress {
		ids[id] = true
		run.Updated = laterOf(run.Updated, step.Updated)
		switch step.State {
		case stepDone, stepSkipped:
			run.Steps.Done++
		case stepRunning:
			run.Steps.Running++
		case stepFailed:
			run.Steps.Failed++
		}
	}
	run.Steps.Total = len(ids)
	return run, true
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

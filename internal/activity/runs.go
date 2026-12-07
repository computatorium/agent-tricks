package activity

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// The step and run words below are the ones internal/record writes. This package
// does not import record, which would pull the whole research and catalog tree
// into the hook path; a test pins them to record's constants.
const (
	stepDone    = "done"
	stepSkipped = "skipped"
	stepRunning = "running"
	stepFailed  = "failed"
)

type nodeID struct {
	ID string `json:"id"`
}

// stateHeader is the part of state.json the overview needs. state.json can be
// megabytes of contexts and briefs, and decoding into this struct skips them
// without keeping them.
type stateHeader struct {
	Project  string
	Runs     []runRecord
	Research []struct{ ID, Question string }
}

type runRecord struct {
	ID, Host, Status, Task, Error string
	Started                       time.Time
	Duration                      time.Duration
	Plan                          *struct {
		Root  nodeID   `json:"root"`
		Nodes []nodeID `json:"nodes"`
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
	brief   *Brief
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
		run, ok := record.run(header.Project)
		if !ok {
			out.notes = append(out.notes, fmt.Sprintf("run %s has the unknown status %q", record.ID, record.Status))
			continue
		}
		out.runs = append(out.runs, run)
	}
	if n := len(header.Research); n > 0 {
		last := header.Research[n-1]
		out.brief = &Brief{Project: header.Project, ID: last.ID, Question: last.Question}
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
	if r.Plan != nil && r.Plan.Root.ID != "" {
		ids[r.Plan.Root.ID] = true
		for _, n := range r.Plan.Nodes {
			ids[n.ID] = true
		}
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

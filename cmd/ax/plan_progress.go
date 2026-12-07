package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/record"
)

const progressUsage = "RUN [ASSIGNMENT STATE [--session ID]] [--json]"

var progressCommand = command{
	name: "progress", category: categoryWork, gate: gateNone,
	summary: "Record or read which assignments of a saved plan are done.",
	usage:   progressUsage,
	flags:   append([]flagSpec{{"session", "ID", "Harness session that ran the assignment, so it can be continued"}}, jsonFlag...),
	run:     legacy(func(ctx context.Context, a app) error { return a.trackProgress(ctx) }),
}

// progressView is what ax progress prints and returns as JSON.
type progressView struct {
	Run         string         `json:"run"`
	Status      string         `json:"status"`
	Assignments []progressItem `json:"assignments"`
	Left        []string       `json:"left"`
	Continue    []progressItem `json:"continue"`
}

type progressItem struct {
	ID      string           `json:"id"`
	State   record.StepState `json:"state"`
	Session string           `json:"session,omitempty"`
}

func (a app) trackProgress(ctx context.Context) error {
	words := a.o.words
	if len(words) != 1 && len(words) != 3 {
		return failure.WrongArguments("progress", progressUsage)
	}
	store, err := a.store()
	if err != nil {
		return err
	}
	st, err := store.Read()
	if err != nil {
		return err
	}
	run, err := findRun(st, words[0])
	if err != nil {
		return err
	}
	order, err := assignmentOrder(run)
	if err != nil {
		return err
	}
	if len(words) == 3 {
		state, err := record.ParseStepState(words[2])
		if err != nil {
			return failure.UnknownValue("progress state", words[2], stateNames()).Wrapping(err)
		}
		if err = store.RecordStep(ctx, run.ID, words[1], state, a.o.get("session", ""), order, time.Now().UTC()); err != nil {
			return failure.New("cannot record progress", err.Error()).Misuse().WithHint("ax progress %s", run.ID)
		}
		if st, err = store.Read(); err != nil {
			return err
		}
		run, _ = st.Find(run.ID) // the run was just updated, so it exists
	}
	return a.printProgress(run, order)
}

// findRun finds a run by ID, or the newest with the word "latest".
func findRun(st record.State, id string) (record.Run, error) {
	if id == "latest" && len(st.Runs) > 0 {
		return st.Runs[len(st.Runs)-1], nil
	}
	run, err := st.Find(id)
	if err != nil {
		return run, failure.New("cannot find the run", fmt.Sprintf("no saved run %q", id)).Misuse().WithHint("ax history list")
	}
	return run, nil
}

// assignmentOrder lists the plan's assignment IDs, root first.
func assignmentOrder(run record.Run) ([]string, error) {
	var p core.Plan
	if err := json.Unmarshal(run.Plan, &p); err != nil || p.Root.ID == "" {
		return nil, failure.New("cannot read the run's plan", fmt.Sprintf("run %s kept no plan", run.ID)).Misuse().WithHint("ax history show %s", run.ID)
	}
	order := []string{p.Root.ID}
	for _, n := range p.Nodes {
		order = append(order, n.ID)
	}
	return order, nil
}

func stateNames() []string {
	var names []string
	for _, s := range record.StepStates() {
		names = append(names, string(s))
	}
	return names
}

func (a app) printProgress(run record.Run, order []string) error {
	view := progressView{Run: run.ID, Status: run.Status, Left: run.Remaining(order)}
	for _, id := range order {
		step := run.Progress[id]
		if step.State == "" {
			step.State = record.StepPending
		}
		view.Assignments = append(view.Assignments, progressItem{id, step.State, step.Session})
	}
	for _, id := range run.Continuable(order) {
		view.Continue = append(view.Continue, progressItem{id, run.Progress[id].State, run.Progress[id].Session})
	}
	if a.o.has("json") {
		return a.writeJSON(view)
	}
	p := a.printer()
	p.Line("Run %s  %s  %d of %d done", run.ID, run.Status, len(order)-len(view.Left), len(order))
	for _, item := range view.Assignments {
		if item.Session != "" {
			p.Line("  %-14s %-8s session %s", item.ID, item.State, item.Session)
		} else {
			p.Line("  %-14s %s", item.ID, item.State)
		}
	}
	if len(view.Left) > 0 {
		p.Line("Left  %s", strings.Join(view.Left, ", "))
	}
	for _, item := range view.Continue {
		p.Line("Continue  %s in session %s", item.ID, item.Session)
	}
	return p.Err()
}

// saveExport records an exported plan as a run, so the lead that executes it
// can report progress and, after an interruption, ask what is left.
func (a app) saveExport(ctx context.Context, p core.Plan, host string) (string, error) {
	store, err := a.store()
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	run := record.Run{ID: record.ID(), Host: host, Role: p.Root.Role, Model: p.Root.Model.ID, Task: p.Task, Started: now,
		Status: record.StatusExported, Plan: data, Progress: map[string]record.Step{}}
	for _, id := range append([]string{p.Root.ID}, assignmentIDs(p)...) {
		run.Progress[id] = record.Step{State: record.StepPending, Updated: now}
	}
	return run.ID, store.Save(ctx, run)
}

func assignmentIDs(p core.Plan) []string {
	ids := make([]string, len(p.Nodes))
	for i, n := range p.Nodes {
		ids[i] = n.ID
	}
	return ids
}

// noteResume says what a resume keeps and what starts again, and why sessions
// are not continued: ax starts every assignment as a fresh harness session.
func (a app) noteResume(r record.Run, p core.Plan) {
	order := append([]string{p.Root.ID}, assignmentIDs(p)...)
	left := len(r.Remaining(order))
	a.logPrinter().Line("Resume  %s: %d of %d assignments are done and kept; %d start again as fresh %s sessions (ax cannot continue a harness session).",
		r.ID, len(order)-left, len(order), left, r.Host)
}

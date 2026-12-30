package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/planning"
	"agenttricks/internal/ratings"
	"agenttricks/internal/record"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
	"agenttricks/internal/workflow"
)

func (a app) job() (shape, flow, task string, err error) {
	words := slices.Clone(a.o.words)
	shape = a.o.get("shape", "")
	if len(words) > 0 && core.LooksLikeShape(words[0]) {
		if _, e := core.ParseShape(words[0]); e != nil {
			return "", "", "", e
		}
		shape = words[0]
		words = words[1:]
	}
	flow = a.o.get("workflow", "")
	if flow == "" && len(words) > 0 {
		if flow, err = workflowWord(words[0]); err != nil {
			return "", "", "", err
		}
		words = words[1:]
	}
	if len(words) > 0 && a.o.task != nil {
		return "", "", "", failure.New("cannot read the team", "more than a shape and a workflow came before --").Misuse().WithHint("ax %s SHAPE WORKFLOW -- TASK", a.env.cmd.name)
	}
	task = strings.Join(words, " ")
	if a.o.task != nil {
		task = a.o.text()
	}
	return
}

// workflowWord accepts the word after the shape as a workflow. A word that
// starts like a shape is a malformed shape, and one a letter or two away from
// a built-in workflow is probably a typo; neither silently becomes a workflow.
func workflowWord(word string) (string, error) {
	word = strings.ToLower(strings.TrimSpace(word))
	if looksLikeBrokenShape(word) {
		_, err := core.ParseShape(word)
		if err == nil {
			err = fmt.Errorf("shape %q is not valid", word)
		}
		return "", fmt.Errorf("%w; or name a workflow such as %s", err, strings.Join(settings.WorkflowNames()[:3], ", "))
	}
	for _, name := range core.WorkflowNames(word) {
		if _, known := settings.LookupWorkflow(name); !known && failure.Nearest(name, settings.WorkflowNames()) != "" {
			return "", core.UnknownWorkflow(name)
		}
	}
	return word, nil
}

func (a app) resolveJob(ctx context.Context, cmd string) (core.Request, *core.Recommendation, error) {
	o := a.o
	shape, flow, task, err := a.job()
	if err != nil {
		return core.Request{}, nil, err
	}
	task, checks, err := a.goalPlan(task, o.values["check"])
	if err != nil {
		return core.Request{}, nil, err
	}
	if cmd == "run" && strings.TrimSpace(task) == "" {
		return core.Request{}, nil, errors.New("supply a task after --")
	}
	if shape == "" && o.has("shape") {
		_, err := core.ParseShape(shape)
		return core.Request{}, nil, err
	}
	if shape == "" && cmd == "run" {
		shape = "_"
	}
	req := core.Request{ReadOnly: o.has("read-only"), Shape: shape, Workflow: flow, Task: task, Language: o.get("lang", ""), Mode: o.get("mode", ""), Checks: checks, ExistingSession: o.has("existing-session"), SessionModel: o.get("session-model", ""), SessionEffort: o.get("session-effort", "")}
	rec := planning.Resolve(ctx, a.dir, &req)
	if rec != nil {
		a.acceptPlan(cmd, rec, task, checks)
	}
	return req, rec, ctx.Err()
}

func (a *app) preparePlan(cmd string) (core.Plan, error) {
	o := a.o
	if err := planning.FromFlags(o.values).Apply(&a.cfg); err != nil {
		return core.Plan{}, err
	}
	req := *a.env.job
	if a.usesInventory() {
		models, err := a.inventoryModels()
		if err != nil {
			return core.Plan{}, err
		}
		req.Models = models
	}
	p, err := planning.Build(a.dir, cmd, req, a.cfg)
	p.Recommended = a.env.recommendation
	return p, err
}

func (a app) plan(ctx context.Context, cmd string) error {
	var timeout time.Duration
	if cmd == "run" {
		var err error
		if timeout, err = a.o.executionTimeout(); err != nil {
			return err
		}
	}
	p, err := a.preparePlan(cmd)
	if err != nil {
		return err
	}
	if err := a.assess(ctx, &p); err != nil {
		return err
	}
	a.staleNotice(ctx)
	quote, err := a.o.planQuote(p)
	if err != nil {
		return err
	}
	if cmd != "run" || a.o.has("dry-run") {
		return a.previewPlan(ctx, cmd, p, quote)
	}
	if quote != nil {
		if err := ratings.WritePlanCost(a.log, *quote); err != nil {
			return err
		}
	}
	return a.runPlan(ctx, p, timeout)
}

func (o options) planQuote(p core.Plan) (*ratings.PlanCost, error) {
	if !o.has("input-tokens") && !o.has("output-tokens") && !o.has("max-cost") {
		return nil, nil
	}
	if !o.has("input-tokens") || !o.has("output-tokens") {
		return nil, errors.New("provide both --input-tokens and --output-tokens per session for an estimate")
	}
	in, err := o.integer("input-tokens", 0)
	if err != nil {
		return nil, err
	}
	out, err := o.integer("output-tokens", 0)
	if err != nil {
		return nil, err
	}
	q, err := ratings.QuotePlan(p, ratings.TokenUsage{Input: int64(in), Output: int64(out), Requests: 1})
	if err != nil {
		return nil, err
	}
	if o.has("max-cost") {
		maxCost, err := strconv.ParseFloat(o.get("max-cost", ""), 64)
		if err != nil || math.IsNaN(maxCost) || math.IsInf(maxCost, 0) || maxCost < 0 {
			return nil, errors.New("--max-cost needs a nonnegative dollar amount")
		}
		if q.All.TotalUSD == nil {
			return nil, errors.New("cannot check the cost limit because a price is unavailable")
		}
		if *q.All.TotalUSD > maxCost {
			return nil, fmt.Errorf("projected cost $%.4f exceeds $%.4f", *q.All.TotalUSD, maxCost)
		}
	}
	return &q, nil
}

func (a app) previewPlan(ctx context.Context, cmd string, p core.Plan, quote *ratings.PlanCost) error {
	o, cfg := a.o, a.cfg
	format := o.get("format", cfg.PlanFormat)
	if cmd == "expand" {
		format = o.get("format", cfg.ExpandFormat)
	}
	if o.has("json") {
		format = string(planJSON)
	}
	pf, err := parsePlanFormat(format)
	if err != nil {
		return err
	}
	if cmd != "plan" || pf.isExport() {
		if err := p.ValidateExport(); err != nil {
			return err
		}
	}
	if quote != nil && pf == planJSON {
		return a.writeJSON(struct {
			core.Plan
			Cost *ratings.PlanCost `json:"cost"`
		}{p, quote})
	}
	v, err := core.RenderFor(p, string(pf), core.Capabilities{ASCII: !a.printer().Caps().Unicode})
	if err != nil {
		return err
	}
	a.printer().Text(v)
	if err := a.printer().Err(); err != nil {
		return err
	}
	if quote != nil {
		if err = ratings.WritePlanCost(a.out, *quote); err != nil {
			return err
		}
	}
	if cmd == "expand" && pf.isExport() {
		a.printer().Line("\nHost  %s", cfg.Harness)
		if o.has("existing-session") {
			id, err := a.saveExport(ctx, p, cfg.Harness)
			if err != nil {
				return err
			}
			a.printer().Line("Run  %s", id)
			a.printer().Line("Progress  ax progress %s ASSIGNMENT running|done", id)
		}
		return a.printer().Err()
	}
	return nil
}

func (a app) runPlan(ctx context.Context, p core.Plan, timeout time.Duration) error {
	o, cfg := a.o, a.cfg
	if o.has("existing-session") {
		return failure.New("cannot run in the existing session", "ax run starts fresh harness processes").Misuse().WithHint("ax expand --existing-session, which exports a prompt for the current thread")
	}
	if e := p.ValidateExport(); e != nil {
		return e
	}
	for _, warning := range p.Warnings {
		a.logPrinter().Note("warning: " + warning.Message)
		if warning.Fix != "" {
			a.logPrinter().Note("hint: " + warning.Fix)
		}
	}
	store, e := a.store()
	if e != nil {
		return e
	}
	data, e := json.Marshal(p)
	if e != nil {
		return e
	}
	r := record.Run{ID: record.ID(), Host: cfg.Harness, Role: p.Root.Role, Model: p.Root.Model.ID, Task: p.Task, Started: time.Now().UTC(), Plan: data, Roles: map[string][]string{}}
	for _, n := range append([]core.Assignment{p.Root}, p.Nodes...) {
		ids := r.Roles[n.Role]
		if !slices.Contains(ids, n.Model.ID) {
			r.Roles[n.Role] = append(ids, n.Model.ID)
		}
	}
	state, e := store.Read()
	if e != nil {
		return e
	}
	for _, old := range slices.Backward(state.Runs) {
		if old.Host == r.Host && old.Role == r.Role {
			if old.Model != r.Model {
				a.logPrinter().Line("Model change  %s %s %s. Fresh session. Previous run %s.", old.Model, a.logPrinter().Glyph(ui.GlyphArrow), r.Model, old.ID)
			}
			break
		}
	}

	if cfg.OnModelChange == "archive-and-start-fresh" {
		if err := a.archiveChanged(ctx, store, p); err != nil {
			return err
		}
	}
	return a.execute(ctx, store, &r, p, timeout, cfg)
}

func (a app) archiveChanged(ctx context.Context, store record.Store, p core.Plan) error {

	byRole := map[string]string{}
	for _, n := range append([]core.Assignment{p.Root}, p.Nodes...) {
		byRole[n.Role] = n.Model.ID
	}
	filter := record.ContextFilter{Host: a.cfg.Harness, NewModels: byRole}
	var snap string
	if e := store.UpdateContext(ctx, func(st *record.State) error {
		var err error
		snap, err = st.ArchiveChangedModels(filter)
		return err
	}); e != nil {
		return e
	}
	if snap != "" {
		a.logPrinter().Print("Archived previous model context. Restore with ax migrate restore", snap)
	}

	return nil
}

func (o options) executionTimeout() (time.Duration, error) {
	timeout, err := time.ParseDuration(o.get("timeout", "30m"))
	if err != nil || timeout <= 0 {
		return 0, errors.New("--timeout needs a positive duration, such as 10m")
	}
	return timeout, nil
}

func (a app) execute(ctx context.Context, store record.Store, r *record.Run, p core.Plan, timeout time.Duration, cfg settings.Config) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a.logPrinter().Print("Run", r.ID)
	began := time.Now()
	defer a.holdAwake(ctx, r.ID, timeout, cfg)()
	stopProgress := a.showProgress("Running " + p.Workflow)
	err := workflow.Execute(ctx, p, store, r, a.executionOptions(r.Host, cfg))
	stopProgress()
	a.announce(ctx, p, *r, err, time.Since(began))
	if err != nil && r.Status == "stopped" {
		a.logPrinter().Print("Saved run. Inspect with ax history show", r.ID)
	}
	if err == nil && r.Patch != "" {
		a.printer().Print("Stage with ax apply", r.ID)
	}
	return err
}

// showProgress draws a spinner on standard error while a run works; it is a
// no-op where output is plain.
func (a app) showProgress(label string) func() {
	if a.env == nil {
		return func() {}
	}
	return a.env.errUI.Progress(label)
}

func (a app) executionOptions(host string, cfg settings.Config) workflow.Options {
	return workflow.Options{
		Dir: a.dir, Host: host, ReadOnly: a.o.has("read-only"), AcceptFindings: a.o.has("accept-findings"),
		Out: a.out, Log: a.log, RoleEnabled: func(role string) bool { return cfg.Enabled("role." + role) },
	}
}

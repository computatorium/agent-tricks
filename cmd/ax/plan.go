package main

import (
	"agenttricks/internal/failure"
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
	"agenttricks/internal/prompts"
	"agenttricks/internal/ratings"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
	"agenttricks/internal/workflow"
)

func (a app) job() (shape, flow, task string, err error) {
	words := slices.Clone(a.o.words)
	shape = a.o.get("shape", "_")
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
	if flow == "" {
		flow = "build"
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

func (a app) researchRunner(count int, task, briefID string) (app, error) {
	cfg, err := settings.LoadFor(a.dir, a.o.get("profile", ""), "research", a.cfg.Harness)
	if err != nil {
		return app{}, err
	}
	// A research team launches one lead and the requested number of researchers.
	cfg.Headcount = nil
	cfg.Phases = nil
	o := options{
		words:  []string{".x" + strconv.Itoa(count), "research"},
		task:   []string{task},
		values: map[string][]string{"read-only": {"true"}},
	}
	for _, key := range []string{"model", "effort", "max-parallel"} {
		if a.o.has(key) {
			o.values[key] = a.o.values[key]
		}
	}
	if briefID != "" {
		o.values["research"] = []string{briefID}
	}
	return app{out: a.out, log: a.log, dir: a.dir, cfg: cfg, o: o, env: a.env, ui: a.ui}, nil
}

func (a app) preparePlan(cmd string) (core.Plan, settings.Config, error) {
	o := a.o
	cfg := a.cfg
	shape, flow, task, e := a.job()
	if e != nil {
		return core.Plan{}, cfg, e
	}
	task, checks, e := a.goalPlan(task, o.values["check"])
	if e != nil {
		return core.Plan{}, cfg, e
	}
	if cmd == "run" && strings.TrimSpace(task) == "" {
		return core.Plan{}, cfg, errors.New("supply a task after --")
	}
	if !cfg.Enabled(cmd) || !cfg.Enabled("harness."+cfg.Harness+"."+cmd) {
		return core.Plan{}, cfg, fmt.Errorf("%s %s is disabled", cfg.Harness, cmd)
	}
	for _, f := range []struct{ flag, key string }{{"provider", "provider"}, {"max-parallel", "max_parallel"}, {"repairs", "repairs"}, {"counts", "counts"}, {"phases", "phases"}, {"agents", "agents"}} {
		if o.has(f.flag) {
			if e = cfg.Set(f.key, o.get(f.flag, ""), "invocation"); e != nil {
				return core.Plan{}, cfg, e
			}
		}
	}
	for _, key := range []string{"model", "effort"} {
		var byRole [][2]string
		for _, v := range o.values[key] {
			role, value, ok := strings.Cut(v, "=")
			if ok {
				byRole = append(byRole, [2]string{"role." + role + "." + key, value})
			} else if e = cfg.Set(key, v, "invocation"); e != nil {
				return core.Plan{}, cfg, e
			}
		}
		for _, pair := range byRole {
			if e = cfg.Set(pair[0], pair[1], "invocation"); e != nil {
				return core.Plan{}, cfg, e
			}
		}
	}
	rec := a.recommend(cmd, &shape, &flow, task, checks)
	for _, name := range core.WorkflowNames(flow) {
		if !cfg.Enabled("workflow." + name) {
			return core.Plan{}, cfg, failure.SwitchedOff(cmd, "workflow."+name)
		}
	}
	req := core.Request{ReadOnly: o.has("read-only"), Shape: shape, Workflow: flow, Task: task, Language: o.get("lang", ""), Mode: o.get("mode", ""), Checks: checks, ExistingSession: o.has("existing-session"), SessionModel: o.get("session-model", ""), SessionEffort: o.get("session-effort", "")}
	req.Prompts, e = prompts.Load(a.dir, cfg.Harness)
	if e != nil {
		return core.Plan{}, cfg, e
	}
	if o.has("research") {
		if !cfg.Enabled("research.show") {
			return core.Plan{}, cfg, errors.New("research.show is disabled")
		}
		store, err := a.store()
		if err != nil {
			return core.Plan{}, cfg, err
		}
		st, err := store.Read()
		if err != nil {
			return core.Plan{}, cfg, err
		}
		brief, err := st.ResearchBrief(o.get("research", ""))
		if err != nil {
			return core.Plan{}, cfg, err
		}
		req.Research = brief.Handoff()
		req.ResearchID = brief.ID
	}
	req.Models, e = a.inventoryModels()
	if e != nil {
		return core.Plan{}, cfg, e
	}
	if e = workflow.ValidateChecks(req.Checks); e != nil {
		return core.Plan{}, cfg, e
	}
	p, e := core.Build(req, cfg)
	if e != nil {
		return core.Plan{}, cfg, e
	}
	p.Recommended = rec
	if e = gatePlan(cfg, p); e != nil {
		return core.Plan{}, cfg, e
	}
	return p, cfg, nil
}

// gatePlan refuses a plan that needs a role or phase the user switched off.
func gatePlan(cfg settings.Config, p core.Plan) error {
	for _, n := range append([]core.Assignment{p.Root}, p.Nodes...) {
		if !cfg.Enabled("role."+n.Role) || !cfg.Enabled("phase."+n.Phase) {
			return fmt.Errorf("plan requires disabled role %s or phase %s", n.Role, n.Phase)
		}
	}
	return nil
}

func (a app) plan(ctx context.Context, cmd string) error {
	o := a.o
	preview := cmd != "run" || o.has("dry-run")
	var timeout time.Duration
	if cmd == "run" {
		var err error
		timeout, err = o.executionTimeout()
		if err != nil {
			return err
		}
	}
	p, cfg, e := a.preparePlan(cmd)
	if e != nil {
		return e
	}
	warnings, estimates := a.readiness(p, cfg)
	p.Warnings, p.Estimates = append(p.Warnings, warnings...), estimates
	a.staleNotice(ctx)
	var quote *ratings.PlanCost
	if o.has("input-tokens") || o.has("output-tokens") || o.has("max-cost") {
		if !o.has("input-tokens") || !o.has("output-tokens") {
			return errors.New("provide both --input-tokens and --output-tokens per session for an estimate")
		}
		in, err := o.integer("input-tokens", 0)
		if err != nil {
			return err
		}
		out, err := o.integer("output-tokens", 0)
		if err != nil {
			return err
		}
		q, err := ratings.QuotePlan(p, ratings.TokenUsage{Input: int64(in), Output: int64(out), Requests: 1})
		if err != nil {
			return err
		}
		quote = &q
		if o.has("max-cost") {
			maxCost, err := strconv.ParseFloat(o.get("max-cost", ""), 64)
			if err != nil || math.IsNaN(maxCost) || math.IsInf(maxCost, 0) || maxCost < 0 {
				return errors.New("--max-cost needs a nonnegative dollar amount")
			}
			if q.All.TotalUSD == nil {
				return errors.New("cannot check the cost limit because a price is unavailable")
			}
			if *q.All.TotalUSD > maxCost {
				return fmt.Errorf("projected cost $%.4f exceeds $%.4f", *q.All.TotalUSD, maxCost)
			}
		}
		if !preview {
			if err = ratings.WritePlanCost(a.log, q); err != nil {
				return err
			}
		}
	}
	if preview {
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
	if o.has("existing-session") {
		return failure.New("cannot run in the existing session", "ax run starts fresh harness processes").Misuse().WithHint("ax expand --existing-session, which exports a prompt for the current thread")
	}
	if e := p.ValidateExport(); e != nil {
		return e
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
		byRole := map[string]string{}
		for _, n := range append([]core.Assignment{p.Root}, p.Nodes...) {
			byRole[n.Role] = n.Model.ID
		}
		filter := record.ContextFilter{Host: cfg.Harness, NewModels: byRole}
		var snap string
		if e = store.UpdateContext(ctx, func(st *record.State) error {
			var err error
			snap, err = st.ArchiveChangedModels(filter)
			return err
		}); e != nil {
			return e
		}
		if snap != "" {
			a.logPrinter().Print("Archived previous model context. Restore with ax migrate restore", snap)
		}
	}
	return a.execute(ctx, store, &r, p, timeout, cfg)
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
	err := workflow.Execute(ctx, p, store, r, a.executionOptions(p, r.Host, cfg))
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

func (a app) executionOptions(p core.Plan, host string, cfg settings.Config) workflow.Options {
	opts := workflow.Options{
		Dir: a.dir, Host: host, ReadOnly: a.o.has("read-only"), AcceptFindings: a.o.has("accept-findings"),
		Out: a.out, Log: a.log, RoleEnabled: func(role string) bool { return cfg.Enabled("role." + role) },
	}
	if p.ResearchID != "" {
		opts.ResearchBroker = research.NewBroker(cfg.Enabled("research.read"))
		opts.ResearchBroker.SearchEnabled = cfg.Enabled("research.search")
	}
	return opts
}

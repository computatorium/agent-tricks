package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/measure"
	"agenttricks/internal/planning"
	"agenttricks/internal/record"
	"agenttricks/internal/settings"
	"agenttricks/internal/workflow"
)

func (a app) stateCommand(ctx context.Context, cmd string) error {
	s, e := a.store()
	if e != nil {
		return e
	}
	st, e := s.Read()
	if e != nil {
		return e
	}
	w := a.o.words
	switch cmd {
	case "history":
		return a.history(ctx, cmd, s, st, w)
	case "resume", "apply":
		return a.resumeOrApply(ctx, cmd, s, st, w)
	case "eval":
		return a.eval(ctx, cmd, s, st, w)
	case "migrate":
		return a.migrate(ctx, cmd, s, st, w)
	}
	return a.showUsage(cmd)
}

func (a app) history(ctx context.Context, cmd string, s record.Store, st record.State, w []string) error {
	if len(w) >= 2 && w[0] == "context" {
		if _, e := st.Find(w[1]); e != nil {
			return e
		}
		for _, c := range st.Contexts {
			if c.Run != w[1] {
				continue
			}
			if len(w) == 2 {
				a.printer().Print(c.Session, c.Kind, c.Model)
				continue
			}
			if len(w) != 4 {
				return a.showUsage("history")
			}
			if c.Session != w[2] || c.Kind != w[3] {
				continue
			}
			if c.File == "" {
				a.printer().Print(c.Text)
				return nil
			}
			root, e := os.OpenRoot(s.Dir)
			if e != nil {
				return e
			}
			defer root.Close()
			file, e := root.Open(c.File)
			if e != nil {
				return e
			}
			defer file.Close()
			_, e = io.Copy(a.out, file)
			return e
		}
		if len(w) == 2 {
			return nil
		}
		return failure.New("cannot show that context", "no active artifact of the run matches").WithHint("ax history context %s lists them", w[1])
	}
	if len(w) == 2 && w[0] == "show" {
		r, e := st.Find(w[1])
		if e != nil {
			return e
		}
		return a.writeJSON(r)
	}
	if len(w) > 1 || (len(w) == 1 && w[0] != "list") {
		return a.showUsage(cmd)
	}
	if a.o.has("json") {
		if st.Runs == nil {
			st.Runs = []record.Run{}
		}
		return a.writeJSON(st.Runs)
	}
	for _, r := range st.Runs {
		a.printer().Print(r.ID, r.Status, r.Host, r.Model, r.Task)
	}
	for _, v := range st.Archives {
		a.printer().Print("archive", v.ID, len(v.Runs), "runs", len(v.Contexts), "session artifacts")
	}
	return nil
}

func (a app) resumeOrApply(ctx context.Context, cmd string, s record.Store, st record.State, w []string) error {
	if e := need(w, 1, cmd+" RUN"); e != nil {
		return e
	}
	r, e := st.Find(w[0])
	if e != nil {
		return e
	}
	if cmd == "apply" {
		if r.Status != "completed" {
			return failure.New("cannot apply the run "+r.ID, "it has unresolved work").WithHint("ax resume %s", r.ID)
		}
		return workflow.Apply(ctx, a.dir, r.Base, r.Patch)
	}
	if r.Status == "completed" {
		return failure.New("cannot resume the run "+r.ID, "it already completed").WithHint("ax apply %s", r.ID)
	}
	if r.Status == record.StatusExported {
		return failure.New("cannot resume an exported plan", "a lead inside a harness executes it, not ax").Misuse().WithHint("ax progress %s", r.ID)
	}
	// Probing the run's lock fails fast where waiting on it would block until
	// the other process ends. When the probe fails ax cannot tell, and the
	// run's own lock reports the problem.
	if live, _ := workflow.Live(s, r.ID); live {
		return failure.New("cannot resume run "+r.ID, "it is running in another process").WithHint("ax progress %s", r.ID)
	}
	var saved struct {
		core.Plan
		LegacyID string `json:"research_id"`
	}
	if e = json.Unmarshal(r.Plan, &saved); e != nil {
		return e
	}
	p := saved.Plan
	if saved.LegacyID != "" || slices.Contains(core.WorkflowNames(p.Workflow), "research") {
		return failure.New("cannot resume run "+r.ID, "its workflow has been retired").WithHint("ax history show %s", r.ID)
	}
	a.noteResume(r, p)
	timeout, e := a.o.executionTimeout()
	if e != nil {
		return e
	}
	cfg, e := settings.LoadFor(a.dir, a.o.get("profile", ""), core.PrimaryWorkflow(p.Workflow), r.Host)
	if e != nil {
		return e
	}
	// The same switches as ax run, so resume cannot start what run would refuse.
	gates := []string{"run", "harness." + r.Host + ".run"}
	for _, name := range core.WorkflowNames(p.Workflow) {
		gates = append(gates, "workflow."+name)
	}
	for _, gate := range gates {
		if !cfg.Enabled(gate) {
			return failure.SwitchedOff(cmd+" "+r.ID, gate)
		}
	}
	if e = planning.CheckRoles(cfg, p); e != nil {
		return e
	}
	return a.execute(ctx, s, &r, p, timeout, cfg)
}

func (a app) eval(ctx context.Context, cmd string, s record.Store, st record.State, w []string) error {
	if len(w) != 2 {
		return a.showUsage(cmd)
	}
	x, e := st.Find(w[0])
	if e != nil {
		return e
	}
	y, e := st.Find(w[1])
	if e != nil {
		return e
	}
	return measure.Eval(x, y, a.out)
}

func (a app) migrate(ctx context.Context, cmd string, s record.Store, st record.State, w []string) error {
	if len(w) == 0 {
		return a.showUsage(cmd)
	}
	filters := strings.Fields("host role model id kind session provider action on")
	switch w[0] {
	case "plan", "apply":
		if len(w) != 1 || a.o.task != nil {
			return a.showUsage(cmd)
		}
		for _, name := range filters {
			if a.o.has(name) && strings.TrimSpace(a.o.get(name, "")) == "" {
				return failure.MissingValue(name, "VALUE")
			}
		}
	case "restore":
		if len(w) != 2 || a.o.task != nil {
			return a.showUsage(cmd)
		}
		for _, name := range filters {
			if name != "host" && a.o.has(name) {
				return failure.New("cannot use --"+name+" with ax migrate restore", "restore takes only the snapshot").Misuse().WithHint("ax migrate restore SNAPSHOT")
			}
		}
		return s.UpdateContext(ctx, func(st *record.State) error { return st.Restore(w[1]) })
	default:
		return a.showUsage(cmd)
	}
	f := record.Filter{Host: a.o.get("host", ""), Role: a.o.get("role", ""), Model: a.o.get("model", ""), ID: a.o.get("id", ""), Force: a.o.has("force")}
	scoped := a.o.has("role") || a.o.has("model") || a.o.has("kind") || a.o.has("session") || a.o.has("provider") || a.o.has("action")
	cf := record.ContextFilter{Run: f.ID, Host: f.Host, Model: f.Model, Role: f.Role, Session: a.o.get("session", ""), Kind: a.o.get("kind", ""), Provider: a.o.get("provider", "")}
	if a.o.has("on") {
		if a.o.get("on", "") != "model-change" {
			return failure.UnknownValue("--on value", a.o.get("on", ""), []string{"model-change"})
		}
		scoped = true
		cf.Host = a.cfg.Harness
		cf.NewModels = map[string]string{}
		models, e := a.inventoryModels()
		if e != nil {
			return e
		}
		for _, role := range catalog.Roles() {
			if cf.Role != "" && cf.Role != role {
				continue
			}
			m, e := catalog.Resolve(role, a.cfg.RoleOptions(role, models))
			if e != nil {
				return e
			}
			cf.NewModels[role] = m.ID
		}
	}
	action := a.o.get("action", "archive")
	if action != "archive" && action != "summarize" && action != "reset-to-default" {
		return failure.UnknownValue("migration action", action, []string{"archive", "summarize", "reset-to-default"})
	}
	if scoped {
		if w[0] == "plan" {
			matches := st.MatchingContexts(cf)
			for _, c := range matches {
				a.printer().Print(action, c.Run, c.Session, c.Kind, c.Model)
			}
			a.printer().Print(len(matches), "matching session artifacts")
			return nil
		}
		var id string
		e := s.UpdateContext(ctx, func(st *record.State) error { var err error; id, err = st.ArchiveContexts(cf, action); return err })
		if e == nil {
			a.printer().Print("Snapshot", id)
		}
		return e
	}
	switch w[0] {
	case "plan":
		for _, r := range st.Runs {
			if f.Matches(r) {
				a.printer().Print("archive run", r.ID, r.Task)
			}
		}
		return nil
	case "apply":
		var id string
		e := s.UpdateContext(ctx, func(st *record.State) error { var err error; id, err = st.Archive(f); return err })
		if e == nil {
			a.printer().Print("Snapshot", id)
		}
		return e
	}
	return a.showUsage(cmd)
}

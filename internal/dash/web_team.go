package dash

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/host"
	"agenttricks/internal/planning"
	"agenttricks/internal/settings"
	"agenttricks/internal/usage"
)

const screenTeam screenID = "team"

type webHost struct {
	Name    string `json:"name"`
	Display string `json:"display"`
}

type webTeamOptions struct {
	Project   string    `json:"project"`
	Harness   string    `json:"harness"`
	Hosts     []webHost `json:"hosts"`
	Workflows []string  `json:"workflows"`
	Counts    []string  `json:"counts"`
	Phases    []string  `json:"phases"`
	Efforts   []string  `json:"efforts"`
	Roles     []string  `json:"roles"`
}

func (m *model) teamOptions() *webTeamOptions {
	roles := catalog.Roles()
	counts, _ := settings.Lookup("counts")
	phases, _ := settings.Lookup("phases")
	options := &webTeamOptions{
		Project: filepath.Base(m.o.Project), Harness: m.cfg.Harness,
		Workflows: settings.WorkflowNames(), Counts: counts.Values, Phases: phases.Values,
		Efforts: catalog.EffortNames(), Roles: roles[:],
	}
	for _, info := range host.List() {
		options.Hosts = append(options.Hosts, webHost{info.Name, info.DisplayName})
	}
	return options
}

type webTeamRequest struct {
	Task      string             `json:"task"`
	Harness   string             `json:"harness"`
	Workflow  string             `json:"workflow"`
	Shape     string             `json:"shape"`
	Checks    []string           `json:"checks"`
	Overrides planning.Overrides `json:"overrides"`
}

type webPreview struct {
	Plan     core.Plan         `json:"plan"`
	Harness  string            `json:"harness"`
	Commands map[string]string `json:"commands"`
	RunNote  string            `json:"run_note,omitempty"`
}

// Task text belongs in the POST body, never in browser history or the shared
// view cache. The server selects the project and never executes the commands.
func (h *webHandler) serveTeam(w http.ResponseWriter, r *http.Request) {
	var input webTeamRequest
	if err := readWebJSON(r.Body, &input); err != nil {
		webStatus(w, http.StatusBadRequest, "ax: preview team: the JSON is invalid or larger than 16 KiB")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := h.preview(ctx, input)
	if err != nil {
		webStatus(w, http.StatusBadRequest, strings.Join(failure.Lines(failure.During("preview team", err)), "\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// A changed draft can abort the response while it is being sent.
	_ = json.NewEncoder(w).Encode(result)
}

func (h *webHandler) preview(ctx context.Context, input webTeamRequest) (webPreview, error) {
	o := h.m.o
	req := core.Request{
		Task: strings.TrimSpace(input.Task), Shape: strings.TrimSpace(input.Shape),
		Workflow: strings.ToLower(strings.TrimSpace(input.Workflow)), Checks: input.Checks, MaxDelegates: 256,
	}
	if req.Task == "" || strings.ContainsRune(req.Task, 0) {
		return webPreview{}, errors.New("enter a task without null characters")
	}
	if input.Harness == "" {
		input.Harness = o.Host
	}
	rec := planning.Resolve(ctx, o.Project, &req)
	if err := ctx.Err(); err != nil {
		return webPreview{}, err
	}
	cfg, err := settings.LoadFor(o.Project, o.Profile, core.PrimaryWorkflow(req.Workflow), input.Harness)
	if err != nil {
		return webPreview{}, err
	}
	if err := input.Overrides.Apply(&cfg); err != nil {
		return webPreview{}, err
	}
	info, err := host.Lookup(cfg.Harness)
	if err != nil {
		return webPreview{}, err
	}
	p, err := planning.Build(o.Project, "plan", req, cfg)
	if err != nil {
		return webPreview{}, err
	}
	var plans []usage.Plan
	if h.m.loaded.Load() {
		plans = o.Session.Plans()
	}
	if err := planning.Assess(ctx, o.Project, cfg.Harness, &p, nil, plans, o.Now()); err != nil {
		return webPreview{}, err
	}
	p.Prompts, p.Recommended = nil, rec
	out := webPreview{Plan: p, Harness: info.DisplayName, RunNote: info.RunNote}
	out.Commands = input.commands(req, o.Project, cfg, p.ValidateExport() == nil, info.RunNote == "")
	return out, ctx.Err()
}

func (input webTeamRequest) commands(req core.Request, project string, cfg settings.Config, export, run bool) map[string]string {
	args := " " + req.Shape + " " + planning.Quote(req.Workflow)
	args += " --project " + planning.Quote(project) + " --host " + planning.Quote(cfg.Harness)
	args += " --profile " + planning.Quote(cfg.Profile) + input.Overrides.Flags()
	for _, check := range req.Checks {
		args += " --check " + planning.Quote(check)
	}
	args += " -- " + planning.Quote(req.Task)
	commands := map[string]string{"plan": "ax plan" + args}
	for _, action := range []string{"expand", "run"} {
		if export && (action != "run" || run) && cfg.Enabled(action) && cfg.Enabled("harness."+cfg.Harness+"."+action) {
			commands[action] = "ax " + action + args
		}
	}
	return commands
}

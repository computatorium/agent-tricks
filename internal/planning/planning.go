// Package planning resolves a job for both the CLI and the local dashboard.
// It never launches a harness, runs an acceptance check or saves a run.
package planning

import (
	"context"
	"fmt"
	"strings"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/dirs"
	"agenttricks/internal/failure"
	"agenttricks/internal/prompts"
	"agenttricks/internal/ratings"
	"agenttricks/internal/settings"
	"agenttricks/internal/workflow"
)

// Resolve chooses the workflow before loading its settings. Explicit shapes
// and direct runs keep their original team size.
func Resolve(ctx context.Context, dir string, req *core.Request) *core.Recommendation {
	if req.Shape == "" && strings.TrimSpace(req.Task) != "" {
		rec := req.Recommend(projectFacts(ctx, dir, len(req.Checks) > 0))
		req.Shape, req.Workflow = rec.Shape, rec.Workflow
		return &rec
	}
	if req.Shape == "" {
		req.Shape = "_"
	}
	if req.Workflow == "" {
		req.Workflow = "build"
	}
	return nil
}

// Models only consults the on-disk inventory or the published catalog.
func Models(src catalog.InventorySource) ([]catalog.Model, error) {
	if src.Endpoint == "" && src.Account == "" {
		return ratings.ResolutionModels("")
	}
	if src.Endpoint == "" || src.Account == "" {
		return nil, failure.New("cannot read a model inventory", "no endpoint and account are set").Misuse().WithHint("--endpoint URL --account SCOPE, or the settings inventory.endpoint and inventory.account")
	}
	dir, err := dirs.Cache()
	if err != nil {
		return nil, err
	}
	inv, err := catalog.Load(dir, src)
	return inv.Models, err
}

// applyRoles gives role-specific choices precedence over a global override,
// regardless of the order in which they appeared.
func applyRoles(cfg *settings.Config, key string, values []string) error {
	var overrides [][2]string
	for _, v := range values {
		role, value, ok := strings.Cut(v, "=")
		if ok {
			overrides = append(overrides, [2]string{"role." + role + "." + key, value})
		} else if err := cfg.Set(key, v, "invocation"); err != nil {
			return err
		}
	}
	for _, pair := range overrides {
		if err := cfg.Set(pair[0], pair[1], "invocation"); err != nil {
			return err
		}
	}
	return nil
}

func Build(dir, action string, req core.Request, cfg settings.Config) (core.Plan, error) {
	if !cfg.Enabled(action) || !cfg.Enabled("harness."+cfg.Harness+"."+action) {
		return core.Plan{}, fmt.Errorf("%s %s is disabled", cfg.Harness, action)
	}
	for _, name := range core.WorkflowNames(req.Workflow) {
		if !cfg.Enabled("workflow." + name) {
			return core.Plan{}, failure.SwitchedOff(action, "workflow."+name)
		}
	}
	if err := workflow.ValidateChecks(req.Checks); err != nil {
		return core.Plan{}, err
	}
	var err error
	req.Prompts, err = prompts.Load(dir, cfg.Harness)
	if err != nil {
		return core.Plan{}, err
	}
	if req.Models == nil {
		inventory := cfg.Inventory
		inventory.Provider = cfg.Provider
		req.Models, err = Models(inventory)
		if err != nil {
			return core.Plan{}, err
		}
	}
	p, err := core.Build(req, cfg)
	if err != nil {
		return core.Plan{}, err
	}
	return p, CheckRoles(cfg, p)
}

// CheckRoles refuses a plan that needs a role or phase the user switched off.
func CheckRoles(cfg settings.Config, p core.Plan) error {
	for _, n := range append([]core.Assignment{p.Root}, p.Nodes...) {
		if !cfg.Enabled("role."+n.Role) || !cfg.Enabled("phase."+n.Phase) {
			return fmt.Errorf("plan requires disabled role %s or phase %s", n.Role, n.Phase)
		}
	}
	return nil
}

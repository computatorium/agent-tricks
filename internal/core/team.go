package core

import (
	"fmt"
	"strings"

	"agenttricks/internal/settings"
)

func Assign(shape Shape, workflow string, phases []string, repairs, parallel int) (Topology, error) {
	return teamOptions{phases: phases, repairs: repairs, parallel: parallel, mode: string(CountEach), limit: maxDelegatedSessions}.assign(shape, workflow)
}

type teamOptions struct {
	phases                   []string
	repairs, parallel, limit int
	mode                     string
	target                   *int
}

type layer struct {
	role  string
	count int
}

type phases struct {
	review, fix, integrate bool
}

type schedule struct {
	root                                   Node
	layers                                 []layer
	reviews, fixers, integrations, repairs int
	scopedReviews, scopedIntegrations      bool
	count                                  int
}

func (o teamOptions) assign(shape Shape, workflow string) (Topology, error) {
	counts, err := parseShapeFields(shape.Fields)
	if err != nil {
		return Topology{}, shapeError(shape.Raw, err)
	}
	if o.parallel < 1 {
		return Topology{}, fmt.Errorf("max_parallel must allow at least one live session for the root")
	}
	if o.repairs < 0 {
		return Topology{}, fmt.Errorf("repair rounds must be nonnegative")
	}
	var selected phases
	for _, phase := range o.phases {
		switch strings.ToLower(strings.TrimSpace(phase)) {
		case "review":
			selected.review = true
		case "fix", "repair":
			selected.fix = true
		case "integrate", "integration":
			selected.integrate = true
		default:
			return Topology{}, fmt.Errorf("unknown phase %q (use review, fix, or integrate)", phase)
		}
	}
	role := shapeWorkflowRole(workflow)
	layers := teamLayers(shape, counts, role)
	count, err := o.sizeLayers(layers, selected)
	if err != nil {
		return Topology{}, err
	}
	plan, err := o.schedule(workflow, role, layers, selected, count)
	if err != nil {
		return Topology{}, err
	}
	topology := plan.topology(o.parallel)
	if o.target != nil && topology.Delegated != *o.target {
		return Topology{}, fmt.Errorf("requested %d agents, but this workflow has %d required and %d conditional sessions", *o.target, topology.Delegated, topology.Conditional)
	}
	return topology, nil
}

func teamLayers(shape Shape, counts [3]int, workflowRole string) []layer {
	var layers []layer
	switch {
	case len(shape.Fields) == 1:
		layers = []layer{{workflowRole, counts[0]}}
	case len(shape.Fields) == 2 && shape.Fields[0] == ".":
		layers = []layer{{workflowRole, counts[1]}}
	case len(shape.Fields) == 2:
		layers = []layer{{"orchestrator", counts[0]}, {"builder", counts[1]}}
	default:
		layers = []layer{{"orchestrator", counts[0]}, {"coordinator", counts[1]}, {"builder", counts[2]}}
	}
	leaf := &layers[len(layers)-1]
	if leaf.role == "builder" && (workflowRole == "reviewer" || workflowRole == "fixer" || workflowRole == "integrator") {
		leaf.role = workflowRole
	}

	return layers
}

// Expand the compact counts before allocating any agents. A total headcount
// reserves room for the required phases as well as the parent layers.
func (o teamOptions) sizeLayers(layers []layer, phases phases) (int, error) {
	mode, target := o.mode, o.target
	if _, err := ParseCountMode(mode); err != nil {
		return 0, err
	}
	if target != nil && (*target < 0 || *target > o.limit) {
		return 0, fmt.Errorf("agent headcount must be between 0 and %d", o.limit)
	}
	var sessionCount int
	parentCount := 1
	for i := range layers {
		layer := &layers[i]
		if target != nil && i == len(layers)-1 {
			reserved := sessionCount
			if phases.review && layer.role != "reviewer" {
				reserved++
			}
			if phases.integrate && layer.role != "integrator" {
				reserved++
			}
			if *target < reserved {
				return 0, fmt.Errorf("requested %d agents, but earlier roles and required phases already need %d", *target, reserved)
			}
			layer.count = *target - reserved
		} else if CountMode(mode) == CountEach {
			if layer.count > o.limit/parentCount {
				return 0, fmt.Errorf("shape exceeds the limit of %d delegated sessions", o.limit)
			}
			layer.count *= parentCount
		}
		if layer.count > o.limit-sessionCount {
			return 0, fmt.Errorf("shape exceeds the limit of %d delegated sessions", o.limit)
		}
		sessionCount += layer.count
		if layer.count > 0 {
			parentCount = layer.count
		}
	}

	return sessionCount, nil
}

func (o teamOptions) schedule(workflow, workflowRole string, layers []layer, selected phases, sessionCount int) (schedule, error) {
	review, fix, integrate := selected.review, selected.fix, selected.integrate
	repairs, parallel := o.repairs, o.parallel
	leaf := layers[len(layers)-1]
	rootRole := workflowRole
	if sessionCount > 0 {
		rootRole = "orchestrator"
	}
	var initialReviews, directFixers, integrations int
	switch leaf.role {
	case "reviewer":
		initialReviews, layers = leaf.count, layers[:len(layers)-1]
	case "fixer":
		directFixers, layers = leaf.count, layers[:len(layers)-1]
	case "integrator":
		integrations, layers = leaf.count, layers[:len(layers)-1]
	}
	rootFixes, rootIntegrates := rootRole == "fixer", rootRole == "integrator"
	if rootFixes || rootIntegrates {
		sessionCount++
	}
	scopedReviews, scopedIntegrations := initialReviews > 0, integrations > 0
	if workflowRole == "reviewer" && rootRole != "reviewer" && initialReviews == 0 && !review {
		return schedule{}, fmt.Errorf("the %s workflow requires at least one reviewer; increase the delegated headcount", workflow)
	}
	if review && initialReviews == 0 {
		initialReviews = 1
		sessionCount++
	}
	if integrate && integrations == 0 && !rootIntegrates {
		integrations = 1
		sessionCount++
	}
	if fix && repairs > 0 && initialReviews == 0 && directFixers == 0 && !rootFixes && rootRole != "reviewer" {
		return schedule{}, fmt.Errorf("repair rounds need an initial review (enable the review phase)")
	}
	sessionCount += directFixers + integrations
	if sessionCount > o.limit || fix && repairs > (o.limit-sessionCount)/2 {
		return schedule{}, fmt.Errorf("phases exceed the limit of %d delegated sessions", o.limit)
	}
	if fix {
		sessionCount += 2 * repairs
	} else {
		repairs = 0
	}
	depth := 0
	for _, item := range layers {
		if item.count > 0 {
			depth++
		}
	}
	if scopedReviews || directFixers > 0 || scopedIntegrations {
		depth++
	}
	if sessionCount > 0 {
		required := max(2, 1+depth)
		if parallel < required {
			return schedule{}, parallelTooLow{limit: parallel, need: required}
		}
	}

	root := Node{ID: shapeRootID, Role: rootRole, Phase: "root", Fresh: rootRole == "reviewer"}
	if rootFixes {
		root.Phase = "direct-fix"
	} else if rootIntegrates {
		root.Phase = "integrate"
	}
	return schedule{root: root, layers: layers, count: sessionCount, reviews: initialReviews, fixers: directFixers, integrations: integrations, repairs: repairs, scopedReviews: scopedReviews, scopedIntegrations: scopedIntegrations}, nil
}

// shapeWorkflowRole is the role a workflow gives its delegates, from the one
// workflow table. A name not in the table is a custom workflow: builder.
func shapeWorkflowRole(workflow string) string {
	if w, ok := settings.LookupWorkflow(workflow); ok {
		return w.Role
	}
	return "builder"
}

// parallelTooLow says max_parallel leaves no slot for a delegate at the plan's
// depth; need is the smallest limit that does.
type parallelTooLow struct{ limit, need int }

func (e parallelTooLow) Error() string {
	return fmt.Sprintf("max_parallel=%d leaves no delegated session slot at this depth; the root and owner chain need at least %d live sessions", e.limit, e.need)
}

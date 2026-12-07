package core

import (
	"fmt"

	"agenttricks/internal/failure"
	"strings"

	"agenttricks/internal/advise"
	"agenttricks/internal/catalog"
	"agenttricks/internal/prompts"
	"agenttricks/internal/settings"
)

// invocationSource is how the command line labels settings it applies from flags.
const invocationSource = "invocation"

type Request struct {
	ResearchID                            string
	Research                              string
	Prompts                               prompts.Set
	CountMode                             string
	Headcount                             *int
	Shape, Workflow, Task, Language, Mode string
	Phases                                []string
	ReadOnly, ExistingSession             bool
	SessionModel, SessionEffort           string
	Checks                                []string
	Models                                []catalog.Model
}

type Assignment struct {
	Node
	Does   string            `json:"does"`
	Writes string            `json:"writes"`
	Checks []string          `json:"checks,omitempty"`
	Model  catalog.Selection `json:"model"`
}

type Plan struct {
	Prompts      prompts.Set     `json:"prompts,omitempty"`
	CountMode    string          `json:"count_mode"`
	Headcount    int             `json:"-"` // equals Delegated, which the JSON carries
	TargetAgents *int            `json:"target_agents,omitempty"`
	Shape        string          `json:"shape"`
	Fields       []string        `json:"fields"`
	Workflow     string          `json:"workflow"`
	Workflows    []string        `json:"workflows,omitempty"`
	Task         string          `json:"task"`
	Research     string          `json:"research,omitempty"`
	ResearchID   string          `json:"research_id,omitempty"`
	Language     string          `json:"language,omitempty"`
	Mode         string          `json:"mode,omitempty"`
	Profile      string          `json:"profile"`
	Phases       []string        `json:"phases,omitempty"`
	Checks       []string        `json:"checks,omitempty"`
	Root         Assignment      `json:"root"`
	Nodes        []Assignment    `json:"nodes"`
	Delegated    int             `json:"delegated"`
	Conditional  int             `json:"conditional"`
	Waves        int             `json:"waves"`
	MaxParallel  int             `json:"max_parallel"`
	Recommended  *Recommendation `json:"recommendation,omitempty"`
	Warnings     []Warning       `json:"warnings,omitempty"`
	Estimates    *Estimates      `json:"estimates,omitempty"`
	Suggestions  []Advice        `json:"suggestions,omitempty"`
}

// Advice is a model or effort suggestion for one role in the plan.
type Advice struct {
	Role string `json:"role"`
	advise.Suggestion
}

func Build(req Request, cfg settings.Config) (Plan, error) {
	shape, err := ParseShape(req.Shape)
	if err != nil {
		return Plan{}, err
	}
	if req.Workflow == "" {
		return Plan{}, failure.New("cannot plan", "the workflow is empty").Misuse().WithHint("ax plan %s build -- TASK", req.Shape)
	}
	customWorkflow := func(name string) bool { return req.Prompts.Get(prompts.WorkflowKey(name)).Text != "" }
	works, err := ParseLeadWorkflows(req.Workflow, customWorkflow)
	if err != nil {
		return Plan{}, err
	}
	if len(works) > 1 {
		if leads := leadCount(shape.Fields); leads != len(works) {
			return Plan{}, LeadCountError(shape.Raw, leads, len(works))
		}
	}
	if req.Mode != "" {
		if _, err := ParseReviewMode(req.Mode); err != nil {
			return Plan{}, err
		}
	}
	phases := req.Phases
	if phases == nil {
		phases = cfg.Phases
	}
	mode := req.CountMode
	if mode == "" {
		mode = cfg.CountMode
	}
	if mode == "" {
		mode = string(CountEach)
	}
	target := req.Headcount
	// A stored agents setting must not override a count typed in the shape, but
	// the --agents flag, applied with the invocation source, does.
	if target == nil && (!shapeTypesCount(shape.Fields) || cfg.Sources["agents"] == invocationSource) {
		target = cfg.Headcount
	}
	topology, workflows, err := assignRaising(shape, works, phases, cfg.Repairs, cfg.MaxParallel, mode, target)
	if err != nil {
		return Plan{}, err
	}
	fitOwnerLifetimes(&topology, cfg.MaxParallel)
	if req.ReadOnly {
		// A read-only run cannot produce a patch for repairs or fresh patch reviews.
		var previousWave, wave int
		runnable := topology.Nodes[:0]
		for _, n := range topology.Nodes {
			if n.Phase == "fix" || n.Phase == "re-review" || n.Phase == "integration-review" {
				topology.Conditional--
				continue
			}
			if n.Wave != previousWave {
				previousWave = n.Wave
				wave++
			}
			n.Wave = wave
			runnable = append(runnable, n)
		}
		topology.Nodes, topology.Waves = runnable, wave
	}
	p := Plan{CountMode: mode, Headcount: topology.Delegated, TargetAgents: target, Shape: shape.Raw, Fields: shape.Fields, Workflow: workflowSpec(works), Workflows: workflows, Task: req.Task, Language: req.Language,
		Mode: req.Mode, Profile: cfg.Profile, Phases: phases, Checks: req.Checks, Research: req.Research, ResearchID: req.ResearchID, Nodes: make([]Assignment, 0, len(topology.Nodes)-1),
		Delegated: topology.Delegated, Conditional: topology.Conditional, Waves: topology.Waves, MaxParallel: cfg.MaxParallel}
	models := make(map[string]catalog.Selection)
	for _, n := range topology.Nodes {
		r := cfg.Roles[n.Role]
		options := cfg.RoleOptions(n.Role, req.Models)
		a := Assignment{Node: n}
		var writes writeScope
		a.Does, writes, a.Checks = describe(n, req.Checks, req.ReadOnly, req.ExistingSession)
		a.Writes = string(writes)
		if n.ID == "root" {
			a.Fresh = !req.ExistingSession
		}
		if n.ID == "root" && req.ExistingSession {
			if n.Role == "reviewer" {
				p.Warnings = append(p.Warnings, Warning{"session", "A reviewer needs a fresh read-only session, and this one is not.", "Start a fresh read-only session for the review, or use ax run."})
			}
			actual := req.SessionModel
			if actual == "" {
				actual = "unknown"
				p.Warnings = append(p.Warnings, Warning{"session", "The host has not reported the current session model.", "Pass --session-model MODEL to ax expand."})
			}
			a.Model = catalog.Selection{Requested: r.Model, ID: actual, Route: "current-session", NativeEffort: req.SessionEffort}
			chosen, resolveErr := catalog.Resolve(n.Role, options)
			if resolveErr != nil {
				p.Warnings = append(p.Warnings, Warning{"session", fmt.Sprintf("Cannot compare the current session with the configured %s model: %v.", n.Role, resolveErr), "Set the model with ax config set role." + n.Role + ".model MODEL."})
			}
			if r.Model != "" && r.Model != actual && chosen.ID != actual && chosen.Route+"/"+chosen.ID != actual {
				p.Warnings = append(p.Warnings, Warning{"session", fmt.Sprintf("The current session uses %s, not %s.", actual, r.Model), "Launch a fresh root session with " + r.Model + ", or run ax run."})
			}
			if r.Effort != "" && r.Effort != req.SessionEffort && (chosen.NativeEffort == "" || chosen.NativeEffort != req.SessionEffort) {
				p.Warnings = append(p.Warnings, Warning{"session", fmt.Sprintf("The current session has not confirmed effort %s.", r.Effort), "Pass --session-effort " + r.Effort + " once the session runs at it."})
			}
		} else {
			model, ok := models[n.Role]
			if !ok {
				model, err = catalog.Resolve(n.Role, options)
				if err != nil {
					return Plan{}, fmt.Errorf("%s (%s): %w", n.ID, n.Role, err)
				}
				models[n.Role] = model
			}
			a.Model = model
		}
		if n.ID == "root" {
			p.Root = a
		} else {
			p.Nodes = append(p.Nodes, a)
		}
	}
	p.Prompts = p.selectPrompts(req.Prompts)
	if cfg.Option("suggest.show") != "off" {
		p.Suggestions = p.advise()
	}
	return p, nil
}

// advise checks each distinct role and model against the built-in catalog.
func (p Plan) advise() []Advice {
	var advice []Advice
	seen := make(map[string]bool)
	for _, a := range append([]Assignment{p.Root}, p.Nodes...) {
		if seen[a.Role] || a.Model.Route == "current-session" {
			continue
		}
		seen[a.Role] = true
		s, ok := advise.Suggest(advise.Input{Task: p.Task, Role: a.Role, Model: a.Model.ID, Effort: a.Model.Effort})
		if ok {
			advice = append(advice, Advice{Role: a.Role, Suggestion: s})
		}
	}
	return advice
}

// ValidateExport checks the native-host budget: every owner stays live from its
// own start until its last descendant finishes. It is the hard stop for
// expand and run; ax plan only warns.
func (p Plan) ValidateExport() error {
	need := RequiredParallel(p)
	if need <= p.MaxParallel {
		return nil
	}
	return failure.Newf("cannot export the plan", "it needs %d live sessions at once while owners wait for their children, but max_parallel is %d", need, p.MaxParallel).
		Misuse().WithHint("--max-parallel %d", need)
}

func WorkerPrompt(p Plan, id string) (string, error) {
	a := p.Root
	if id != a.ID {
		found := false
		for _, w := range p.Nodes {
			if id == w.ID {
				a = w
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("unknown assignment %q", id)
		}
	}
	var owned []string
	for _, w := range p.Nodes {
		if w.Owner == a.ID && w.RequiresBrief() {
			owned = append(owned, w.ID)
		}
	}
	return AssignmentPrompt(p, a, owned), nil
}

func AssignmentPrompt(p Plan, a Assignment, owned []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task\n%s\n\nAssignment\n%s (%s)", p.Task, a.ID, a.Role)
	if a.Owner != "" {
		fmt.Fprintf(&b, ", reports to %s", a.Owner)
	}
	b.WriteString(".\n")
	for _, key := range p.assignmentPromptKeys(a) {
		writeDirection(&b, p.Prompts.Get(key))
	}
	writeDirection(&b, p.Prompts.Get("role."+a.Role))
	if a.Phase == "direct-fix" {
		writeDirection(&b, p.direction("function.direct-fix"))
	}
	if a.Role == "reviewer" {
		writeDirection(&b, p.Prompts.Get("function.review-session"))
		writeDirection(&b, p.Prompts.Get(p.reviewPromptKey()))
		if a.Phase == "re-review" || a.Phase == "integration-review" {
			writeDirection(&b, p.Prompts.Get("function.rereview"))
		}
	}
	if len(owned) > 0 {
		writeDirection(&b, p.Prompts.Get("function.delegate"))
		fmt.Fprintf(&b, "Owned assignments: %s.\n", strings.Join(owned, ", "))
	}
	if a.Condition != "" {
		fmt.Fprintf(&b, "Start condition: %s\n", a.Condition)
	}
	if a.Follows > 0 {
		fmt.Fprintf(&b, "Start after lead %d finishes; read what it made.\n", a.Follows)
	}
	if a.Writes != "" {
		fmt.Fprintf(&b, "May write: %s\n", a.Writes)
	}
	if p.Language != "" {
		fmt.Fprintf(&b, "Language: %s\n", p.Language)
	}
	for _, c := range p.Checks {
		fmt.Fprintf(&b, "Acceptance check: %s\n", c)
	}
	if p.Research != "" {
		b.WriteString("\nResearch evidence\n")
		writeDirection(&b, p.direction("frame.research-evidence"))
		b.WriteString(p.Research)
	}
	return b.String()
}

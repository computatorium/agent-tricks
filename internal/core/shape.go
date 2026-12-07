package core

import (
	"agenttricks/internal/failure"
	"agenttricks/internal/settings"
	"fmt"
	"strconv"
	"strings"
)

type Shape struct {
	Raw    string   `json:"raw"`
	Fields []string `json:"fields"`
}

type Node struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Owner       string `json:"owner,omitempty"`
	Scoped      bool   `json:"scoped,omitempty"`
	Fresh       bool   `json:"fresh"`
	Wave        int    `json:"wave"`
	Phase       string `json:"phase"`
	Conditional bool   `json:"conditional"`
	Condition   string `json:"condition,omitempty"`
	After       string `json:"after,omitempty"`
	// Lead, Workflow and Follows are set when one plan holds leads that do
	// different work: the lead's number, its workflow, and the lead it follows.
	Lead     int    `json:"lead,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Follows  int    `json:"follows,omitempty"`
}

func (n Node) RequiresBrief() bool { return n.Scoped || n.Phase == "delegation" }

type Topology struct {
	Nodes       []Node `json:"nodes"`
	Delegated   int    `json:"delegated"`
	Conditional int    `json:"conditional"`
	Waves       int    `json:"waves"`
}

const (
	shapeRootID          = "root"
	maxDelegatedSessions = 100_000
)

// shapeExamples are valid shapes shown in every shape error.
const shapeExamples = ".x2, 2x5, 2x_x5"

// normalizeShape is the one place the grammar's forgiveness lives: surrounding
// space is ignored and x is case-insensitive. The Pi extension mirrors it.
func normalizeShape(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// LooksLikeShape reports whether s is made only of shape characters, so the
// command line can tell a shape from a workflow or command name. It does not
// say the shape is valid; ParseShape does.
func LooksLikeShape(s string) bool {
	s = normalizeShape(s)
	return s != "" && strings.Trim(s, "0123456789_.x") == ""
}

func ParseShape(s string) (Shape, error) {
	s = normalizeShape(s)
	fields := strings.Split(s, "x")
	if left, right, ok := strings.Cut(s, "_x_"); ok && left != "" && right != "" && !strings.ContainsAny(left+right, "x_") {
		fields = []string{left, "_", right}
	}
	if _, err := parseShapeFields(fields); err != nil {
		return Shape{}, shapeError(s, err)
	}
	return Shape{Raw: s, Fields: fields}, nil
}

// shapeError says what is wrong, shows valid examples and, when a small repair
// makes the input valid, offers that form.
func shapeError(s string, cause error) error {
	why := fmt.Sprintf("%v; valid shapes look like %s", cause, shapeExamples)
	near := nearestShape(s)
	if near != "" {
		why += fmt.Sprintf(" (did you mean %q?)", near)
	}
	e := failure.New(fmt.Sprintf("invalid shape %q", s), why).Misuse()
	if near != "" {
		return e.WithHint("ax plan %s build -- TASK", near)
	}
	return e.WithHint("ax plan 2x5 build -- TASK; ax help plan explains shapes")
}

// nearestShape repairs the common slips: another letter or a symbol where x
// belongs, a bare underscore beside an x, or more than three fields.
func nearestShape(s string) string {
	var fixed strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r == '_', r == '.':
			fixed.WriteRune(r)
		default:
			fixed.WriteByte('x')
		}
	}
	candidate := strings.ReplaceAll(fixed.String(), "_x_", "x_x")
	candidate = strings.ReplaceAll(candidate, "_x", "x_x")
	fields := strings.Split(candidate, "x")
	for len(fields) > 1 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	if len(fields) > 3 {
		fields = fields[:3]
	}
	candidate = strings.Join(fields, "x")
	if candidate == s || candidate == "" {
		return ""
	}
	if _, err := ParseShape(candidate); err != nil {
		return ""
	}
	return candidate
}

// NearestShape suggests the valid shape closest to a mistyped word, or "" when
// no small repair makes it valid.
func NearestShape(word string) string { return nearestShape(normalizeShape(word)) }

// LooksLikeShapeTypo reports whether a word that is not shape-shaped is one
// repair away from a shape: it holds a digit and NearestShape finds a valid
// form, as in "2y5". The caller checks workflow and command names first.
func LooksLikeShapeTypo(word string) bool {
	word = normalizeShape(word)
	return !LooksLikeShape(word) && strings.ContainsAny(word, "0123456789") && nearestShape(word) != ""
}

// NotShapeError is the error for a word that is neither a shape nor a known
// workflow: it names the word, shows examples and offers the nearest shape.
func NotShapeError(word string) error {
	word = strings.TrimSpace(word)
	why := "valid shapes look like " + shapeExamples
	near := NearestShape(word)
	if near != "" {
		why += fmt.Sprintf(" (did you mean %q?)", near)
	}
	e := failure.New(fmt.Sprintf("not a shape: %q", word), why).Misuse()
	if near != "" {
		return e.WithHint("ax plan %s build -- TASK", near)
	}
	return e.WithHint("ax plan 2x5 build -- TASK; ax help plan explains shapes")
}

// shapeTypesCount reports whether the user wrote a count in the shape.
func shapeTypesCount(fields []string) bool {
	for _, field := range fields {
		if strings.ContainsAny(field, "0123456789") {
			return true
		}
	}
	return false
}

func parseShapeFields(fields []string) ([3]int, error) {
	var counts [3]int
	if len(fields) == 0 || len(fields) > len(counts) || len(strings.Join(fields, "")) == 0 {
		return counts, fmt.Errorf("expected one to three fields separated by x")
	}
	for i, field := range fields {
		switch field {
		case "", "_":
			continue
		case ".":
			if i == 0 {
				continue
			}
			return counts, fmt.Errorf("the current agent (.) belongs in the first field")
		}
		for _, c := range field {
			if c < '0' || c > '9' {
				return counts, fmt.Errorf("field %d must be a count, _, or an empty field", i+1)
			}
		}
		count, err := strconv.Atoi(field)
		if err != nil {
			return counts, fmt.Errorf("field %d count is out of range", i+1)
		}
		counts[i] = count
	}
	return counts, nil
}

func Assign(shape Shape, workflow string, phases []string, repairs, parallel int) (Topology, error) {
	return assign(shape, workflow, phases, repairs, parallel, string(CountEach), nil)
}

func assign(shape Shape, workflow string, phases []string, repairs, parallel int, mode string, target *int) (Topology, error) {
	counts, err := parseShapeFields(shape.Fields)
	if err != nil {
		return Topology{}, shapeError(shape.Raw, err)
	}
	if parallel < 1 {
		return Topology{}, fmt.Errorf("max_parallel must allow at least one live session for the root")
	}
	if repairs < 0 {
		return Topology{}, fmt.Errorf("repair rounds must be nonnegative")
	}
	var review, fix, integrate bool
	for _, phase := range phases {
		switch strings.ToLower(strings.TrimSpace(phase)) {
		case "review":
			review = true
		case "fix", "repair":
			fix = true
		case "integrate", "integration":
			integrate = true
		default:
			return Topology{}, fmt.Errorf("unknown phase %q (use review, fix, or integrate)", phase)
		}
	}
	type layer struct {
		role  string
		count int
	}
	workflowRole := shapeWorkflowRole(workflow)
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
	if leaf.role == "builder" && (workflowRole == "reviewer" || workflowRole == "fixer" || workflowRole == "integrator" || workflowRole == "researcher") {
		leaf.role = workflowRole
	}
	if _, err := ParseCountMode(mode); err != nil {
		return Topology{}, err
	}
	if target != nil && (*target < 0 || *target > maxDelegatedSessions) {
		return Topology{}, fmt.Errorf("agent headcount must be between 0 and %d", maxDelegatedSessions)
	}
	var sessionCount int
	parentCount := 1
	for i := range layers {
		layer := &layers[i]
		if target != nil && i == len(layers)-1 {
			reserved := sessionCount
			if review && layer.role != "reviewer" {
				reserved++
			}
			if integrate && layer.role != "integrator" {
				reserved++
			}
			if *target < reserved {
				return Topology{}, fmt.Errorf("requested %d agents, but earlier roles and required phases already need %d", *target, reserved)
			}
			layer.count = *target - reserved
		} else if CountMode(mode) == CountEach {
			if layer.count > maxDelegatedSessions/parentCount {
				return Topology{}, fmt.Errorf("shape exceeds the limit of %d delegated sessions", maxDelegatedSessions)
			}
			layer.count *= parentCount
		}
		if layer.count > maxDelegatedSessions-sessionCount {
			return Topology{}, fmt.Errorf("shape exceeds the limit of %d delegated sessions", maxDelegatedSessions)
		}
		sessionCount += layer.count
		if layer.count > 0 {
			parentCount = layer.count
		}
	}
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
		return Topology{}, fmt.Errorf("the %s workflow requires at least one reviewer; increase the delegated headcount", workflow)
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
		return Topology{}, fmt.Errorf("repair rounds need an initial review (enable the review phase)")
	}
	sessionCount += directFixers + integrations
	if sessionCount > maxDelegatedSessions || fix && repairs > (maxDelegatedSessions-sessionCount)/2 {
		return Topology{}, fmt.Errorf("phases exceed the limit of %d delegated sessions", maxDelegatedSessions)
	}
	if fix {
		sessionCount += 2 * repairs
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
			return Topology{}, parallelTooLow{limit: parallel, need: required}
		}
	}

	topology := Topology{Nodes: make([]Node, 1, 1+sessionCount)}
	topology.Nodes[0] = Node{ID: shapeRootID, Role: rootRole, Phase: "root", Fresh: rootRole == "reviewer"}
	switch {
	case rootFixes:
		topology.Nodes[0].Phase = "direct-fix"
	case rootIntegrates:
		topology.Nodes[0].Phase = "integrate"
	}
	rootOwners := []string{shapeRootID}
	roleCounts := make(map[string]int, 6)
	parents := make(map[string]string)
	appendLayer := func(role string, count int, owners []string, phase, condition string, scoped bool) []string {
		ids := make([]string, 0, count)
		liveAncestors := make(map[string]bool)
		waveSize := 0
		base := roleCounts[role]
		for ownerIndex, owner := range owners[:min(len(owners), count)] {
			// A nested host can keep each ancestor live while its child runs.
			var ancestors []string
			for parent := owner; parent != shapeRootID; parent = parents[parent] {
				ancestors = append(ancestors, parent)
			}
			for i := ownerIndex; i < count; i += len(owners) {
				extra := 0
				for _, ancestor := range ancestors {
					if !liveAncestors[ancestor] {
						extra++
					}
				}
				if waveSize == 0 || 1+waveSize+len(liveAncestors)+1+extra > parallel {
					topology.Waves++
					clear(liveAncestors)
					waveSize = 0
				}
				for _, ancestor := range ancestors {
					liveAncestors[ancestor] = true
				}
				waveSize++
				id := role + "-" + strconv.Itoa(base+i+1)
				ids = append(ids, id)
				parents[id] = owner
				topology.Nodes = append(topology.Nodes, Node{
					ID: id, Role: role, Owner: owner, Scoped: scoped, Fresh: role == "reviewer" || role == "researcher",
					Wave: topology.Waves, Phase: phase, Conditional: condition != "", Condition: condition,
				})
			}
		}
		roleCounts[role] += count
		if condition == "" {
			topology.Delegated += count
		} else {
			topology.Conditional += count
		}
		return ids
	}
	owners := rootOwners
	for _, item := range layers {
		if item.count > 0 {
			owners = appendLayer(item.role, item.count, owners, "delegation", "", true)
		}
	}
	phaseOwners := func(scoped bool) []string {
		if scoped {
			return owners
		}
		return rootOwners
	}
	reviewAfter := func(id, phase, condition string) {
		appendLayer("reviewer", 1, rootOwners, phase, id+condition, false)
		topology.Nodes[len(topology.Nodes)-1].After = id
	}
	appendLayer("reviewer", initialReviews, phaseOwners(scopedReviews), "review", "", scopedReviews)
	if rootFixes {
		reviewAfter(shapeRootID, "re-review", " produces an updated candidate.")
	}
	// Direct fixers are independent, so they share waves; only the parallel
	// limit splits them.
	for _, fixer := range appendLayer("fixer", directFixers, owners, "direct-fix", "", true) {
		reviewAfter(fixer, "re-review", " produces an updated candidate.")
	}
	if fix {
		for range repairs {
			fixer := appendLayer("fixer", 1, rootOwners, "fix", "A finding is accepted for repair.", false)[0]
			reviewAfter(fixer, "re-review", " produces an updated candidate.")
		}
	}
	integrators := appendLayer("integrator", integrations, phaseOwners(scopedIntegrations), "integrate", "", scopedIntegrations)
	if rootIntegrates {
		integrators = append(integrators, shapeRootID)
	}
	for _, integrator := range integrators {
		reviewAfter(integrator, "integration-review", " makes a material edit.")
	}
	if target != nil && topology.Delegated != *target {
		return Topology{}, fmt.Errorf("requested %d agents, but this workflow has %d required and %d conditional sessions", *target, topology.Delegated, topology.Conditional)
	}
	return topology, nil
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

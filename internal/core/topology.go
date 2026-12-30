package core

import "strconv"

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

type waveBuilder struct {
	Topology
	parallel   int
	roleCounts map[string]int
	parents    map[string]string
}

func (plan schedule) topology(parallel int) Topology {
	b := waveBuilder{Topology: Topology{Nodes: make([]Node, 1, 1+plan.count)}, parallel: parallel, roleCounts: make(map[string]int, 6), parents: make(map[string]string)}
	b.Nodes[0] = plan.root
	rootOwners := []string{shapeRootID}
	owners := rootOwners
	for _, item := range plan.layers {
		if item.count > 0 {
			owners = b.add(item.role, item.count, owners, "delegation", "", true)
		}
	}
	phaseOwners := func(scoped bool) []string {
		if scoped {
			return owners
		}
		return rootOwners
	}
	reviewAfter := func(id, phase, condition string) {
		b.add("reviewer", 1, rootOwners, phase, id+condition, false)
		b.Nodes[len(b.Nodes)-1].After = id
	}
	b.add("reviewer", plan.reviews, phaseOwners(plan.scopedReviews), "review", "", plan.scopedReviews)
	if plan.root.Role == "fixer" {
		reviewAfter(shapeRootID, "re-review", " produces an updated candidate.")
	}
	// Direct fixers are independent, so they share waves; only the parallel
	// limit splits them.
	for _, fixer := range b.add("fixer", plan.fixers, owners, "direct-fix", "", true) {
		reviewAfter(fixer, "re-review", " produces an updated candidate.")
	}
	for range plan.repairs {
		fixer := b.add("fixer", 1, rootOwners, "fix", "A finding is accepted for repair.", false)[0]
		reviewAfter(fixer, "re-review", " produces an updated candidate.")
	}
	integrators := b.add("integrator", plan.integrations, phaseOwners(plan.scopedIntegrations), "integrate", "", plan.scopedIntegrations)
	if plan.root.Role == "integrator" {
		integrators = append(integrators, shapeRootID)
	}
	for _, integrator := range integrators {
		reviewAfter(integrator, "integration-review", " makes a material edit.")
	}
	return b.Topology
}

func (b *waveBuilder) add(role string, count int, owners []string, phase, condition string, scoped bool) []string {
	ids := make([]string, 0, count)
	liveAncestors := make(map[string]bool)
	waveSize := 0
	base := b.roleCounts[role]
	for ownerIndex, owner := range owners[:min(len(owners), count)] {
		// A nested host can keep each ancestor live while its child runs.
		var ancestors []string
		for parent := owner; parent != shapeRootID; parent = b.parents[parent] {
			ancestors = append(ancestors, parent)
		}
		for i := ownerIndex; i < count; i += len(owners) {
			extra := 0
			for _, ancestor := range ancestors {
				if !liveAncestors[ancestor] {
					extra++
				}
			}
			if waveSize == 0 || 1+waveSize+len(liveAncestors)+1+extra > b.parallel {
				b.Waves++
				clear(liveAncestors)
				waveSize = 0
			}
			for _, ancestor := range ancestors {
				liveAncestors[ancestor] = true
			}
			waveSize++
			id := role + "-" + strconv.Itoa(base+i+1)
			ids = append(ids, id)
			b.parents[id] = owner
			b.Nodes = append(b.Nodes, Node{
				ID: id, Role: role, Owner: owner, Scoped: scoped, Fresh: role == "reviewer",
				Wave: b.Waves, Phase: phase, Conditional: condition != "", Condition: condition,
			})
		}
	}
	b.roleCounts[role] += count
	if condition == "" {
		b.Delegated += count
	} else {
		b.Conditional += count
	}
	return ids
}

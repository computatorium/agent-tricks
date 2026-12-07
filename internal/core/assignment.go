package core

// roleTraits is the one table of what each role does, what it may write and
// whether the plan's acceptance checks gate its work. The wording is short
// because it is shown on every row of a plan.
type roleTraits struct {
	does   string
	writes writeScope
	gated  bool
}

// writeScope says where a role may write. The names are shown to people, so a
// scope is a phrase, not a code.
type writeScope string

const (
	writesNothing   writeScope = "nothing"
	writesCheckout  writeScope = "own checkout, scope in its brief"
	writesIntegrate writeScope = "the integration checkout"
	writesTree      writeScope = "the working tree of this session"
)

var traits = map[string]roleTraits{
	"orchestrator": {"splits the task, briefs its agents, accepts their work", writesNothing, true},
	"coordinator":  {"splits its slice, briefs its agents, accepts their work", writesNothing, true},
	"builder":      {"implements its part of the task", writesCheckout, true},
	"researcher":   {"gathers evidence and cites it", writesNothing, false},
	"reviewer":     {"reviews the candidate and reports findings", writesNothing, false},
	"fixer":        {"repairs the findings it is given", writesCheckout, true},
	"integrator":   {"merges the revisions into one candidate", writesIntegrate, true},
}

var phaseDoes = map[string]string{
	"re-review":          "re-reviews the updated candidate",
	"integration-review": "reviews the merged candidate",
	"fix":                "repairs accepted findings",
	"direct-fix":         "repairs its assigned findings",
	"integrate":          "merges the revisions into one candidate",
}

// describe fills what an assignment does, may write and is checked by.
func describe(a Node, checkList []string, readOnly, existingSession bool) (does string, writes writeScope, checks []string) {
	t, ok := traits[a.Role]
	if !ok {
		t = traits["builder"]
	}
	does, writes = t.does, t.writes
	if text, ok := phaseDoes[a.Phase]; ok {
		does = text
	}
	if a.ID == shapeRootID && writes == writesCheckout && existingSession {
		writes = writesTree
	}
	if readOnly {
		writes = writesNothing
	}
	if t.gated {
		checks = checkList
	}
	return does, writes, checks
}

package record

import (
	"slices"

	"agenttricks/internal/failure"
)

// Goal keeps the current outcome, runnable checks and evidence for a project.
type Goal struct {
	Outcome        string
	Checks         []string
	Evidence       []string
	CheckEvidence  map[string][]string `json:",omitempty"`
	PreviousChecks []GoalCheck         `json:",omitempty"`
}

// GoalCheck is a command and the notes recorded for it. An empty Evidence
// list means there is no recorded evidence for the check.
type GoalCheck struct {
	Command  string   `json:"command"`
	Evidence []string `json:"evidence"`
}

// GoalView presents active checks and historical check evidence separately.
type GoalView struct {
	Outcome        string      `json:"outcome"`
	Checks         []GoalCheck `json:"checks"`
	Evidence       []string    `json:"evidence"`
	PreviousChecks []GoalCheck `json:"previous_checks"`
}

// Revise preserves notes. Evidence follows the outcome and the check it was
// recorded for. A removed check does not regain its evidence if re-added.
// A nil checks slice keeps the current list.
func (g *Goal) Revise(outcome string, checks []string) error {
	if g.Outcome == "" {
		return noGoal("update the goal")
	}
	outcomeChanged := outcome != "" && outcome != g.Outcome
	for _, command := range g.Checks {
		if !outcomeChanged && (checks == nil || slices.Contains(checks, command)) {
			continue
		}
		if evidence := g.CheckEvidence[command]; len(evidence) != 0 {
			g.PreviousChecks = append(g.PreviousChecks, GoalCheck{Command: command, Evidence: evidence})
			delete(g.CheckEvidence, command)
		}
	}
	if outcomeChanged {
		g.Outcome = outcome
	}
	if checks != nil {
		g.Checks = slices.Clone(checks)
	}
	return nil
}

// AddEvidence records a general note or attaches it to each named check.
func (g *Goal) AddEvidence(text string, checks []string) error {
	if g.Outcome == "" {
		return noGoal("add to the goal")
	}
	if len(checks) == 0 {
		g.Evidence = append(g.Evidence, text)
		return nil
	}
	for _, command := range checks {
		if !slices.Contains(g.Checks, command) {
			return failure.Newf("cannot add evidence for a goal check", "%q is not a current check", command).
				Misuse().WithHint("ax goal status")
		}
	}
	if g.CheckEvidence == nil {
		g.CheckEvidence = make(map[string][]string)
	}
	for i, command := range checks {
		if !slices.Contains(checks[:i], command) {
			g.CheckEvidence[command] = append(g.CheckEvidence[command], text)
		}
	}
	return nil
}

func noGoal(operation string) error {
	return failure.New("cannot "+operation, "no goal is set").WithHint("ax goal set OUTCOME")
}

func (g Goal) View() GoalView {
	v := GoalView{
		Outcome:        g.Outcome,
		Checks:         make([]GoalCheck, 0, len(g.Checks)),
		Evidence:       append([]string{}, g.Evidence...),
		PreviousChecks: append([]GoalCheck{}, g.PreviousChecks...),
	}
	for _, command := range g.Checks {
		v.Checks = append(v.Checks, GoalCheck{
			Command: command, Evidence: append([]string{}, g.CheckEvidence[command]...),
		})
	}
	return v
}

package core

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/settings"
)

// LeadWork is the workflow one lead does. After says the lead starts once the
// lead before it has finished, so it can work on what that lead made.
type LeadWork struct {
	Workflow string
	After    bool
}

// ParseLeadWorkflows reads the workflow word of a plan: names joined by "," for
// leads that work side by side and "+" for a lead that follows the previous
// one, as in "review,build" or "build+review". Every name is checked, so an
// unknown one gets the nearest known name. known reports a custom workflow
// the project defines.
func ParseLeadWorkflows(spec string, known func(string) bool) ([]LeadWork, error) {
	var leads []LeadWork
	after := false
	for word := range splitLeadSpec(strings.ToLower(strings.TrimSpace(spec))) {
		if word.name == "" {
			return nil, failure.New(fmt.Sprintf("invalid workflow list %q", spec), "a name is missing between the separators").Misuse().
				WithHint("ax plan 2x5 review,build -- TASK")
		}
		name := settings.WorkflowName(word.name)
		if _, ok := settings.LookupWorkflow(name); !ok && (known == nil || !known(name)) {
			return nil, UnknownWorkflow(word.name)
		}
		leads = append(leads, LeadWork{Workflow: name, After: after && len(leads) > 0})
		after = word.followed
	}
	return leads, nil
}

type leadWord struct {
	name     string
	followed bool // the separator after this word is "+"
}

func splitLeadSpec(spec string) func(yield func(leadWord) bool) {
	return func(yield func(leadWord) bool) {
		start := 0
		for i := 0; i <= len(spec); i++ {
			if i < len(spec) && spec[i] != ',' && spec[i] != '+' {
				continue
			}
			if !yield(leadWord{name: spec[start:i], followed: i < len(spec) && spec[i] == '+'}) {
				return
			}
			start = i + 1
		}
	}
}

// UnknownWorkflow is the one failure for a workflow name nobody defined.
func UnknownWorkflow(name string) error {
	names := settings.WorkflowNames()
	e := failure.New(fmt.Sprintf("unknown workflow %q", name), "the built-in workflows are "+strings.Join(names, ", ")).Misuse()
	if near := failure.Nearest(name, names); near != "" {
		return e.WithHint("%s is the nearest; a workflow of your own needs ax prompt set %s", near, "workflow."+name)
	}
	return e.WithHint("ax prompt set workflow.%s -- TEXT defines a workflow of your own", name)
}

// leadCount is how many leads a shape has: the first layer that has sessions.
// For 2x5 and 2x_x5 that is 2, for .x2x5 it is the 2 coordinators, and for .x2
// it is the 2 delegates themselves.
func leadCount(fields []string) int {
	counts, err := parseShapeFields(fields)
	if err != nil {
		return 0
	}
	for _, count := range counts {
		if count > 0 {
			return count
		}
	}
	return 0
}

// leadShape is the shape of one lead: the lead layer reduced to a single lead.
func leadShape(shape Shape) Shape {
	fields := slices.Clone(shape.Fields)
	for i, field := range fields {
		if n, err := strconv.Atoi(field); err == nil && n > 0 {
			fields[i] = "1"
			break
		}
	}
	return Shape{Raw: strings.Join(fields, "x"), Fields: fields}
}

// LeadCountError is the usage error for a workflow list that does not match
// the shape's leads.
func LeadCountError(shape string, leads, workflows int) error {
	return failure.Newf(fmt.Sprintf("shape %s has %d leads", shape, leads), "%d workflows were named; name one workflow per lead, or one for all", workflows).Misuse().
		WithHint("ax plan %s %s -- TASK", shape, strings.Join(exampleWorkflows(leads), ","))
}

type leadPart struct {
	work     LeadWork
	topology Topology
}

// assignLeads builds each lead's own topology and joins them under one root.
// Leads that fit the parallel limit together share their waves; a lead that
// follows another, or that does not fit, starts after it.
func assignLeads(shape Shape, works []LeadWork, phases []string, repairs, parallel int) (Topology, []string, error) {
	var parts []leadPart
	for _, work := range works {
		sub, err := assign(leadShape(shape), work.Workflow, phases, repairs, parallel, string(CountEach), nil)
		if err != nil {
			return Topology{}, nil, fmt.Errorf("lead %d (%s): %w", len(parts)+1, work.Workflow, err)
		}
		parts = append(parts, leadPart{work, sub})
	}
	merged := Topology{Nodes: []Node{parts[0].topology.Nodes[0]}}
	idCount := map[string]int{}
	var groupEnd, offset, concurrent int
	names := make([]string, 0, len(parts))
	for i, part := range parts {
		peak := leadPeak(part.topology)
		if i == 0 || part.work.After || 1+concurrent+peak > parallel {
			offset, concurrent = groupEnd, 0
		}
		concurrent += peak
		rename := map[string]string{shapeRootID: shapeRootID}
		for _, n := range part.topology.Nodes[1:] {
			id := n.Role + "-" + strconv.Itoa(idCount[n.Role]+1)
			idCount[n.Role]++
			rename[n.ID] = id
			n.ID, n.Owner, n.Wave = id, rename[n.Owner], n.Wave+offset
			if n.After != "" {
				n.After = rename[n.After]
			}
			n.Lead, n.Workflow = i+1, part.work.Workflow
			if part.work.After {
				n.Follows = i
			}
			merged.Nodes = append(merged.Nodes, n)
		}
		groupEnd = max(groupEnd, offset+part.topology.Waves)
		merged.Delegated += part.topology.Delegated
		merged.Conditional += part.topology.Conditional
		names = append(names, part.work.Workflow)
	}
	slices.SortStableFunc(merged.Nodes, func(a, b Node) int { return cmp.Compare(a.Wave, b.Wave) })
	merged.Waves = groupEnd
	return merged, names, nil
}

// leadPeak is the most sessions a lead has live at once, not counting the root.
func leadPeak(t Topology) int {
	perWave := map[int]int{}
	nested := 0
	for _, n := range t.Nodes[1:] {
		perWave[n.Wave]++
		if n.Owner != shapeRootID {
			nested = 1
		}
	}
	peak := 0
	for _, count := range perWave {
		peak = max(peak, count)
	}
	return peak + nested
}

// assignWork is assign for one workflow applied to every lead, or assignLeads
// for several. workflows is nil in the single case.
func assignWork(shape Shape, works []LeadWork, phases []string, repairs, parallel int, mode string, target *int) (Topology, []string, error) {
	if len(works) == 1 {
		topology, err := assign(shape, works[0].Workflow, phases, repairs, parallel, mode, target)
		return topology, nil, err
	}
	if CountMode(mode) != CountEach || target != nil {
		return Topology{}, nil, failure.New("cannot plan leads with different work", "counts must apply to each lead, not in total or as a headcount").Misuse().
			WithHint("remove --agents and --counts total, or name one workflow")
	}
	return assignLeads(shape, works, phases, repairs, parallel)
}

// workflowSpec writes the workflows back as typed, with the separators.
func workflowSpec(works []LeadWork) string {
	var b strings.Builder
	for i, work := range works {
		if i > 0 {
			if work.After {
				b.WriteByte('+')
			} else {
				b.WriteByte(',')
			}
		}
		b.WriteString(work.Workflow)
	}
	return b.String()
}

// WorkflowNames lists the workflows of a workflow word such as "review,build".
func WorkflowNames(spec string) []string {
	return strings.FieldsFunc(strings.ToLower(strings.TrimSpace(spec)), func(r rune) bool { return r == ',' || r == '+' })
}

// PrimaryWorkflow is the first workflow of a workflow word. Settings that are
// scoped to a workflow read it; the other leads' workflows only gate the plan.
func PrimaryWorkflow(spec string) string {
	if names := WorkflowNames(spec); len(names) > 0 {
		return names[0]
	}
	return ""
}

// exampleWorkflows are n workflow names alternating review and build, for hints.
func exampleWorkflows(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = []string{"review", "build"}[i%2]
	}
	return names
}

// assignRaising is assignWork, except that a limit too low for the plan's depth
// does not stop planning: the topology is built with the limit it needs, and
// Preflight warns with the --max-parallel that works. Expand and run stop in
// ValidateExport.
func assignRaising(shape Shape, works []LeadWork, phases []string, repairs, parallel int, mode string, target *int) (Topology, []string, error) {
	topology, workflows, err := assignWork(shape, works, phases, repairs, parallel, mode, target)
	var low parallelTooLow
	if errors.As(err, &low) {
		return assignWork(shape, works, phases, repairs, low.need, mode, target)
	}
	return topology, workflows, err
}

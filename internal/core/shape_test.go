package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseShapeRetainsFields(t *testing.T) {
	for input, fields := range map[string][]string{
		".": {"."}, "_": {"_"}, ".x2": {".", "2"},
		"2x5": {"2", "5"}, "2x_x5": {"2", "_", "5"}, "2xx5": {"2", "", "5"},
		"x2x": {"", "2", ""},
	} {
		shape, err := ParseShape(input)
		if err != nil || shape.Raw != input || !reflect.DeepEqual(shape.Fields, fields) {
			t.Errorf("ParseShape(%q) = %+v, %v, want fields %q", input, shape, err, fields)
		}
	}
	for _, input := range []string{"", "x", "xx", "2x5 orchestration", "./2x5", `"2x5"`, "2x.", "-2x5", "1x1x1x1", "999999999999999999999999"} {
		if _, err := ParseShape(input); err == nil {
			t.Errorf("ParseShape(%q) succeeded", input)
		}
	}
}

func TestAssignBalancesOwnershipAndBoundsWaves(t *testing.T) {
	topology := testAssignShape(t, "2x_x5", "orchestration", nil, 0, 4)
	if topology.Delegated != 12 || topology.Conditional != 0 || topology.Waves != 7 {
		t.Fatalf("unexpected budget: %+v", topology)
	}
	for _, input := range []string{"2x5", "2xx5"} {
		if equivalent := testAssignShape(t, input, "orchestration", nil, 0, 4); !reflect.DeepEqual(topology, equivalent) {
			t.Errorf("%s differs from 2x_x5: %+v", input, equivalent)
		}
	}
	nodes := make(map[string]Node)
	owned := make(map[string]int)
	live := make(map[int]map[string]bool)
	for _, node := range topology.Nodes {
		if node.ID != "root" {
			owner, exists := nodes[node.Owner]
			if !exists || owner.Wave >= node.Wave {
				t.Fatalf("owner of %+v did not run in an earlier wave", node)
			}
			owned[node.Owner]++
			if live[node.Wave] == nil {
				live[node.Wave] = make(map[string]bool)
			}
			live[node.Wave][node.ID] = true
			for id := node.Owner; id != ""; id = nodes[id].Owner {
				live[node.Wave][id] = true
			}
		}
		nodes[node.ID] = node
	}
	if owned["orchestrator-1"] != 5 || owned["orchestrator-2"] != 5 {
		t.Fatalf("unbalanced builder ownership: %v", owned)
	}
	for wave, active := range live {
		if len(active) > 4 {
			t.Errorf("wave %d needs %d live sessions", wave, len(active))
		}
	}
	shape, err := ParseShape("1x1x5")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Assign(shape, "orchestration", nil, 0, 3); err == nil {
		t.Fatal("accepted a child assignment that needs four live sessions")
	}
	nested := testAssignShape(t, "1x1x5", "orchestration", nil, 0, 4)
	if nested.Nodes[2].Owner != "orchestrator-1" || nested.Waves != 7 {
		t.Fatalf("unexpected coordinator plan: %+v", nested)
	}
	for _, builder := range nested.Nodes[3:] {
		if builder.Owner != "coordinator-1" || builder.Role != "builder" {
			t.Errorf("unexpected builder assignment: %+v", builder)
		}
	}
}

func TestAssignReviewAndConditionalPhases(t *testing.T) {
	review := testAssignShape(t, ".x2", "review", nil, 0, 4)
	if review.Delegated != 2 || review.Conditional != 0 || review.Waves != 1 {
		t.Fatalf("unexpected review budget: %+v", review)
	}
	for _, node := range review.Nodes[1:] {
		if node.Owner != "root" || node.Role != "reviewer" || node.Phase != "review" || !node.Fresh || !node.Scoped {
			t.Errorf("unexpected delegated review: %+v", node)
		}
	}

	topology := testAssignShape(t, "2x5", "orchestration", []string{"integration", "repair", "review"}, 2, 4)
	if topology.Delegated != 14 || topology.Conditional != 5 || topology.Waves != 14 || len(topology.Nodes) != 20 {
		t.Fatalf("unexpected phased budget: %+v", topology)
	}
	wantPhases := []string{"review", "fix", "re-review", "fix", "re-review", "integrate", "integration-review"}
	for i, node := range topology.Nodes[13:] {
		isConditional := node.Phase != "review" && node.Phase != "integrate"
		if node.Phase != wantPhases[i] || node.Owner != "root" || node.Wave != i+8 || node.Conditional != isConditional || (node.Condition != "") != isConditional || node.Fresh != (node.Role == "reviewer") || node.RequiresBrief() {
			t.Errorf("unexpected %s phase: %+v", wantPhases[i], node)
		}
	}
}

func TestDirectFixersAreRequiredAndReceiveNamedReview(t *testing.T) {
	shape, err := ParseShape(".x2")
	if err != nil {
		t.Fatal(err)
	}
	target := 2
	plan, err := (teamOptions{phases: []string{"fix"}, repairs: 1, parallel: 3, mode: "each", target: &target, limit: maxDelegatedSessions}).assign(shape, "fix")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Delegated != 2 || plan.Conditional != 4 || len(plan.Nodes) != 7 {
		t.Fatalf("unexpected fixes and reviews: %+v", plan)
	}
	reviews := make(map[string]Node)
	var fixers []Node
	for _, n := range plan.Nodes[1:] {
		if n.Role == "reviewer" {
			reviews[n.After] = n
		} else {
			fixers = append(fixers, n)
		}
	}
	if len(fixers) != 3 || fixers[0].Wave != fixers[1].Wave {
		t.Fatalf("independent direct fixers must share a wave: %+v", fixers)
	}
	for i, fixer := range fixers {
		reviewer := reviews[fixer.ID]
		if i < 2 {
			if fixer.Phase != "direct-fix" || fixer.Conditional || fixer.Condition != "" || !fixer.Scoped {
				t.Fatalf("direct fixer: %+v", fixer)
			}
		} else if fixer.Phase != "fix" || !fixer.Conditional || fixer.Condition == "" || fixer.RequiresBrief() {
			t.Fatalf("optional repair: %+v", fixer)
		}
		if reviewer.Phase != "re-review" || !reviewer.Conditional || reviewer.Wave <= fixer.Wave || reviewer.RequiresBrief() {
			t.Fatalf("review of %s: %+v", fixer.ID, reviewer)
		}
	}
	solo := testAssignShape(t, "_", "fix", nil, 0, 2)
	if solo.Delegated != 0 || solo.Conditional != 1 || len(solo.Nodes) != 2 {
		t.Fatalf("standalone fixer: %+v", solo)
	}
	if solo.Nodes[0].Phase != "direct-fix" || solo.Nodes[0].RequiresBrief() || solo.Nodes[1].After != solo.Nodes[0].ID {
		t.Fatalf("standalone fixer review: %+v", solo.Nodes)
	}
}

func TestAssignReportsUnmetConstraints(t *testing.T) {
	for _, input := range []string{".", "_"} {
		solo := testAssignShape(t, input, "build", nil, 0, 1)
		if len(solo.Nodes) != 1 || solo.Nodes[0].Role != "builder" || solo.Waves != 0 {
			t.Errorf("unexpected solo plan for %q: %+v", input, solo)
		}
	}
	shape, err := ParseShape("2x5")
	if err != nil {
		t.Fatal(err)
	}
	for _, constraint := range []struct {
		phases   []string
		repairs  int
		parallel int
		message  string
	}{
		{nil, 0, 1, "no delegated session slot"},
		{nil, 0, 0, "for the root"},
		{[]string{"fix"}, 1, 4, "initial review"},
		{[]string{"unknown"}, 0, 4, "unknown phase"},
		{nil, -1, 4, "nonnegative"},
	} {
		_, err := Assign(shape, "orchestration", constraint.phases, constraint.repairs, constraint.parallel)
		if err == nil || !strings.Contains(err.Error(), constraint.message) {
			t.Errorf("Assign(%+v) returned %v, want %q", constraint, err, constraint.message)
		}
	}
}

func testAssignShape(t *testing.T, input, workflow string, phases []string, repairs, parallel int) Topology {
	t.Helper()
	shape, err := ParseShape(input)
	if err != nil {
		t.Fatal(err)
	}
	topology, err := Assign(shape, workflow, phases, repairs, parallel)
	if err != nil {
		t.Fatal(err)
	}
	return topology
}

func TestEachTotalAndExactHeadcounts(t *testing.T) {
	five, two, one, zero := 5, 2, 1, 0
	tests := []struct {
		shape       string
		mode        string
		headcount   *int
		want        int
		unevenSplit bool
	}{
		{"2x_x5", "each", nil, 12, false},
		{"2x5", "total", nil, 7, true},
		{"2x2x3", "each", nil, 18, false},
		{"2x2x3", "total", nil, 7, false},
		{"2x5", "each", &five, 5, true},
		{"2x5", "each", &two, 2, false},
		{"2x5", "each", &one, -1, false},
		{"_", "each", &zero, 0, false},
		{"100000x100000", "each", nil, -1, false},
	}
	for _, tt := range tests {
		s, err := ParseShape(tt.shape)
		if err != nil {
			t.Fatal(err)
		}
		topo, err := (teamOptions{parallel: 4, mode: tt.mode, target: tt.headcount, limit: maxDelegatedSessions}).assign(s, "orchestration")
		if tt.want < 0 {
			if err == nil {
				t.Errorf("%s/%s accepted invalid headcount", tt.shape, tt.mode)
			}
			continue
		}
		if err != nil || topo.Delegated != tt.want {
			t.Errorf("%s/%s: %+v, %v", tt.shape, tt.mode, topo, err)
			continue
		}
		if tt.unevenSplit {
			owned := map[string]int{}
			for _, n := range topo.Nodes {
				if n.Role == "builder" {
					owned[n.Owner]++
				}
			}
			if owned["orchestrator-1"]-owned["orchestrator-2"] != 1 {
				t.Errorf("unexpected ownership %v", owned)
			}
		}
	}
}

func TestShapeForgivingInputAndHelpfulErrors(t *testing.T) {
	for input, raw := range map[string]string{" 2x5 ": "2x5", "2X5": "2x5", ".X2": ".x2", "2X_X5": "2x_x5", "\t_x_\n": "_x_"} {
		shape, err := ParseShape(input)
		if err != nil || shape.Raw != raw || !LooksLikeShape(input) {
			t.Errorf("ParseShape(%q) = %+v, %v; LooksLikeShape %v; want raw %q", input, shape, err, LooksLikeShape(input), raw)
		}
	}
	for input, want := range map[string]string{
		"2y5":      `did you mean "2x5"`,
		"2x5x1x1":  `did you mean "2x5x1"`,
		"2_x5":     `did you mean "2x_x5"`,
		"5.5":      ".x2",
		"x":        "2x5",
		"1x2x3x4x": "2x_x5",
	} {
		_, err := ParseShape(input)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "2x_x5") {
			t.Errorf("ParseShape(%q) error = %v, want mention of %q and an example", input, err, want)
		}
	}
	for _, word := range []string{"", "review", "2xreview"} {
		if LooksLikeShape(word) {
			t.Errorf("LooksLikeShape(%q) = true", word)
		}
	}
}

func TestModeEnumsListValidValues(t *testing.T) {
	if m, err := ParseCountMode(" Total "); err != nil || m != CountTotal {
		t.Fatalf("count mode = %v, %v", m, err)
	}
	if _, err := ParseCountMode("some"); err == nil || !strings.Contains(err.Error(), "each, total") {
		t.Fatalf("err = %v", err)
	}
	if _, err := ParseReviewMode("harsh"); err == nil || !strings.Contains(err.Error(), "constructive, adversarial") {
		t.Fatalf("err = %v", err)
	}
}

package record

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestGoalReadsLegacyNotesAndArchivesCheckEvidenceOnOutcomeChange(t *testing.T) {
	var g Goal
	if err := json.Unmarshal([]byte(`{"Outcome":"old","Checks":["first","second"],"Evidence":["carry forward"]}`), &g); err != nil {
		t.Fatal(err)
	}
	if err := g.AddEvidence("evidence for first", []string{"first", "first"}); err != nil {
		t.Fatal(err)
	}
	if err := g.AddEvidence("invalid", []string{"second", "missing"}); err == nil {
		t.Fatal("accepted an unknown check")
	}
	if err := g.Revise("new", nil); err != nil {
		t.Fatal(err)
	}
	view := g.View()
	if view.Outcome != "new" || !slices.Equal(view.Evidence, []string{"carry forward"}) ||
		len(view.Checks) != 2 || len(view.Checks[0].Evidence) != 0 || len(view.Checks[1].Evidence) != 0 ||
		len(view.PreviousChecks) != 1 || view.PreviousChecks[0].Command != "first" ||
		!slices.Equal(view.PreviousChecks[0].Evidence, []string{"evidence for first"}) {
		t.Fatalf("wrong goal view after outcome change: %+v", view)
	}
}

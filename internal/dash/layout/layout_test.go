package layout

import (
	"slices"
	"strings"
	"testing"
)

func TestLayoutRoundTrip(t *testing.T) {
	first, err := Parse(" !SPEND : WIDE , activity:compact ")
	if err != nil {
		t.Fatal(err)
	}
	if first[0] != (Placement{Spend, Wide, true}) || first[1] != (Placement{Activity, Compact, false}) {
		t.Fatalf("wrong explicit placements: %v", first)
	}
	if len(first) != len(Catalog()) {
		t.Fatalf("expected omitted widgets to use defaults: %v", first)
	}
	moved, err := first.Move(Activity, -100)
	if err != nil {
		t.Fatal(err)
	}
	moved, err = moved.Set(Spend, Standard, false)
	if err != nil {
		t.Fatal(err)
	}
	if moved[0].ID != Activity || moved[1] != (Placement{Spend, Standard, false}) || first[0].ID != Spend {
		t.Fatalf("unexpected edit result: original=%v moved=%v", first, moved)
	}
	reloaded, err := Parse(moved.String())
	if err != nil || !slices.Equal(reloaded, moved) {
		t.Fatalf("round trip: got %v, %v; want %v", reloaded, err, moved)
	}
}

func TestLayoutRejectsInvalidPlacements(t *testing.T) {
	for _, example := range []struct{ text, problem string }{
		{"activity", "needs a widget and size"},
		{"missing:wide", "missing"},
		{"activity:giant", "compact"},
		{"activity:wide,!Activity:compact", "more than once"},
		{"spend:wide,", "needs a widget and size"},
	} {
		t.Run(example.text, func(t *testing.T) {
			_, err := Parse(example.text)
			if err == nil || !strings.Contains(err.Error(), example.problem) {
				t.Fatalf("Parse error = %v, want %q", err, example.problem)
			}
		})
	}
}

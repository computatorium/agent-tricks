package host_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"agenttricks/internal/core"
)

// testdata/shape_cases.json is also read by pi_extension_test.mjs, so the Go function and the
// Pi extension's copy are tested against one list. "looks" is core.LooksLikeShape; "shape" is
// the extension's rule, which is the same except that a bare run of x (the alias "x") is a word.
func TestShapeCasesMatchGoRule(t *testing.T) {
	data, err := os.ReadFile("testdata/shape_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input string `json:"input"`
		Looks bool   `json:"looks"`
		Shape bool   `json:"shape"`
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("cases: %v", err)
	}
	for _, c := range cases {
		if got := core.LooksLikeShape(c.Input); got != c.Looks {
			t.Errorf("LooksLikeShape(%q) = %v, want %v", c.Input, got, c.Looks)
		}
		if want := c.Looks && strings.ContainsAny(c.Input, "0123456789_."); want != c.Shape {
			t.Errorf("case %q: shape = %v, but the documented relation gives %v", c.Input, c.Shape, want)
		}
	}
}

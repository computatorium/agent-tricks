package host

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// R1: no code outside an adapter tests for a harness by name; other packages
// ask the adapter table. This scans the rest of the tree for a comparison or a
// switch case on a harness name.
func TestNoCodeOutsideAdaptersBranchesOnAHarnessName(t *testing.T) {
	// Provider routes and log formats can use the same names as harnesses.
	allowed := map[string]string{
		"internal/catalog/select.go": `"cursor" there is a provider route, not the harness`,
		"internal/usage/logs":        "the usage log readers parse each harness's own file format",
	}
	var names []string
	for _, a := range adapters {
		names = append(names, regexp.QuoteMeta(a.Name))
	}
	quoted := `"(` + strings.Join(names, "|") + `)"`
	branch := regexp.MustCompile(`(==|!=)\s*` + quoted + `|case [^:\n]*` + quoted)
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Hidden directories hold copies of the tree, such as agent worktrees under .claude.
		if entry.IsDir() && path != root && strings.HasPrefix(entry.Name(), ".") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		if strings.HasPrefix(rel, "internal/host/") {
			return nil
		}
		for prefix := range allowed {
			if strings.HasPrefix(rel, prefix) {
				return nil
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for number, line := range strings.Split(string(data), "\n") {
			if branch.MatchString(line) {
				t.Errorf("%s:%d tests for a harness by name; ask the adapter table instead: %s", rel, number+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBundledModelDefaults(t *testing.T) {
	if _, err := modelDefaults(); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		harness, effort string
		heavy, budget   bool
		model           string
		budgetChoice    bool
	}{
		{"codex", "", false, false, "", false},
		{"codex", "low", false, true, "luna@latest", true},
		{"claude", "", true, false, "anthropic/opus", false},
		{"claude", "", false, false, "anthropic/sonnet", false},
		{"pi", "", true, false, "openai/gpt-6-luna", false},
		{"agy", "low", false, true, "google/gemini-3.8-flash-low", true},
		{"agy", "", true, false, "google/gemini-3.8-flash-high", false},
		{"agy", "max", false, false, "google/gemini-3.8-flash-medium", false},
		{"cursor", "", false, true, "", false},
		{"nothing", "", false, false, "", false},
	}
	for _, test := range tests {
		model, budgetChoice := DefaultModel(test.harness, test.heavy, test.effort, test.budget)
		if model != test.model || budgetChoice != test.budgetChoice {
			t.Errorf("DefaultModel(%s, heavy %t, %q, budget %t) = %q, %t; want %q, %t", test.harness, test.heavy, test.effort, test.budget, model, budgetChoice, test.model, test.budgetChoice)
		}
	}
	if DefaultProvider("claude") != "anthropic" || DefaultProvider("zed") != "openai" || BudgetEffort("cursor") != "" || BudgetEffort("codex") != "low" {
		t.Error("provider or budget effort defaults changed")
	}
}

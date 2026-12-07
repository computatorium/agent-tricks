package logs

import (
	"os"
	"path/filepath"
	"testing"
)

// symlinkOrSkip links path to target; Windows may refuse without privileges.
func symlinkOrSkip(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
}

func TestLinkedDirectoriesAreReadOnce(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, e *env) []string // returns the extra Claude directories
	}{
		{"account directory linked to the default one", func(t *testing.T, e *env) []string {
			linked := e.path("linked")
			symlinkOrSkip(t, e.path(".claude"), linked)
			return []string{linked}
		}},
		{"shared projects folder", func(t *testing.T, e *env) []string {
			account := e.path("work")
			if err := os.MkdirAll(account, 0o755); err != nil {
				t.Fatal(err)
			}
			symlinkOrSkip(t, e.path(".claude/projects"), filepath.Join(account, "projects"))
			return []string{account}
		}},
		{"same directory spelled twice", func(t *testing.T, e *env) []string {
			return []string{e.path(".claude"), e.path(".claude") + string(filepath.Separator)}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newEnv(t)
			e.appendJSONL(t, ".claude/projects/p/a.jsonl", claudeRow("m1", 1))
			opts := e.options(false)
			opts.ExtraDirs = map[string][]string{"claude": test.setup(t, e)}
			s, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			files, counts, _ := s.discover()
			if len(files) != 1 || counts["claude"] != 1 {
				t.Errorf("files = %d, counted = %d, want each once", len(files), counts["claude"])
			}
		})
	}
}

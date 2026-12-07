package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/testenv"
)

// TestMain confines the tests to a temporary directory and hides installed
// harnesses.
func TestMain(m *testing.M) { testenv.Main(m, withoutHarnessBinaries) }

// withoutHarnessBinaries drops PATH directories that hold a real harness, so probes behave the
// same on a machine that has Claude Code or Cursor installed as on one that has not.
func withoutHarnessBinaries() {
	names := []string{"claude", "codex", "agent", "cursor-agent", "cursor", "pi", "opencode", "agy", "hermes", "code", "zed"}
	var kept []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		found := false
		for _, name := range names {
			for _, ext := range []string{"", ".exe", ".cmd"} {
				if info, err := os.Stat(filepath.Join(dir, name+ext)); err == nil && !info.IsDir() {
					found = true
				}
			}
		}
		if !found {
			kept = append(kept, dir)
		}
	}
	os.Setenv("PATH", strings.Join(kept, string(os.PathListSeparator)))
}

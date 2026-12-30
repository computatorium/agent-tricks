package planning

import (
	"os"
	"path/filepath"
	"testing"

	"agenttricks/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestProjectFactsFindGitSizeAndChecks(t *testing.T) {
	dir := t.TempDir()
	if got := projectFacts(t.Context(), dir, false); got.Git || got.Checks || got.Files != 0 {
		t.Fatalf("empty directory: %+v", got)
	}
	writeTestFile(t, filepath.Join(dir, ".git", "HEAD"), "ref")
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module x")
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a")
	writeTestFile(t, filepath.Join(dir, "sub", "b.go"), "package b")
	writeTestFile(t, filepath.Join(dir, "sub", "c.py"), "")
	writeTestFile(t, filepath.Join(dir, "node_modules", "d.js"), "")
	got := projectFacts(t.Context(), filepath.Join(dir, "sub"), false)
	if !got.Git || got.Checks || got.Files != 2 {
		t.Fatalf("subdirectory: %+v", got)
	}
	got = projectFacts(t.Context(), dir, false)
	if !got.Git || !got.Checks || got.Files != 3 || got.Languages[0] != "go" {
		t.Fatalf("root: %+v", got)
	}
}

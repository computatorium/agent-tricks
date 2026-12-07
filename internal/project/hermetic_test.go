package project

import (
	"agenttricks/internal/failure"
	"agenttricks/internal/testenv"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain confines the tests to a temporary directory and keeps them off the
// real git, whose answer depends on the machine's configuration and on whether
// the temporary directory sits inside a repository.
func TestMain(m *testing.M) {
	testenv.Main(m, func() {
		gitLookup = func(context.Context, string) (string, error) { return "", errNoRepository }
	})
}

func TestDiscoverSkipsUnreadableSubdirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not stop this user from reading")
	}
	dir := t.TempDir()
	projectFixture(t, dir, "go.mod", "module x\n")
	projectFixture(t, dir, "web/package.json", "{}")
	projectFixture(t, dir, "locked/inner/Cargo.toml", "")
	locked := filepath.Join(dir, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) }) // so TempDir cleanup can remove it
	packages, err := Discover(dir, "")
	if err != nil {
		t.Fatalf("one unreadable directory failed discovery: %v", err)
	}
	got := languageNames(packages)
	if len(got["."]) == 0 || len(got["web"]) == 0 {
		t.Errorf("packages = %v, want . and web found", got)
	}
	if langs, err := Detect(dir, ""); err != nil || len(langs) == 0 || langs[0].Name == "Generic" {
		t.Errorf("Detect = %v, %v; want the languages found", langs, err)
	}
	if got := packages[0].Unreadable; len(got) != 1 || got[0] != "locked" {
		t.Errorf("Unreadable = %v, want [locked]", got)
	}
}

// os.Root opens every directory on the way to the start directory for
// reading, so an ancestor that cannot be listed also makes the start
// directory unreachable. That must surface as an error from Discover and
// Detect, never as "Generic".
func TestUnreachableStartIsAnErrorNotGeneric(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not stop this user from reading")
	}
	dir := t.TempDir()
	projectFixture(t, dir, ".git", "gitdir: x\n")
	projectFixture(t, dir, "mid/inner/go.mod", "module x\n")
	mid := filepath.Join(dir, "mid")
	if err := os.Chmod(mid, 0o100); err != nil { // searchable, not listable
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(mid, 0o700) })
	start := filepath.Join(mid, "inner")
	if _, err := Discover(start, ""); err == nil {
		t.Error("Discover hid an unreachable directory")
	}
	if langs, err := Detect(start, ""); err == nil {
		t.Errorf("Detect = %v, want the error", langs)
	}
}

func TestDetectReturnsErrorInsteadOfGeneric(t *testing.T) {
	langs, err := Detect(filepath.Join(t.TempDir(), "missing"), "")
	if err == nil {
		t.Fatalf("Detect of a missing directory = %v, want an error", langs)
	}
}

func TestGitMetadataDirDistinguishesFailures(t *testing.T) {
	old := gitLookup
	t.Cleanup(func() { gitLookup = old })
	tests := []struct {
		name    string
		result  func() (string, error)
		want    string
		wantErr bool
	}{
		{"repository", func() (string, error) { return "/r/.git", nil }, "/r/.git", false},
		{"no repository", func() (string, error) { return "", errNoRepository }, "", false},
		{"git broke", func() (string, error) { return "", errors.New("segfault") }, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitLookup = func(context.Context, string) (string, error) { return tt.result() }
			got, err := gitMetadataDir(t.Context(), t.TempDir())
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}

func TestLockKeyFoldsCase(t *testing.T) {
	if got := lockKey("/Users/Me/Proj"); got != "/users/me/proj" {
		t.Errorf("lockKey = %q", got)
	}
}

func TestLockFileIsRemovedOnRelease(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock, err := lockProject(t.Context(), root, "agents")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ax", "agents.lock")); err != nil {
		t.Fatalf("lock file while held: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ax", "agents.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lock file after release: %v", err)
	}
}

func TestGitDirLockIsRemovedOnRelease(t *testing.T) {
	dir, gitDir := t.TempDir(), t.TempDir()
	old := gitLookup
	t.Cleanup(func() { gitLookup = old })
	gitLookup = func(context.Context, string) (string, error) { return gitDir, nil }
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock, err := lockProject(t.Context(), root, "agents")
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(gitDir); len(entries) != 0 {
		t.Fatalf("lock left in the git directory: %v", entries)
	}
}

func TestEmbeddedLanguagesDecodeLazily(t *testing.T) {
	list, err := builtinLanguages()
	if err != nil || len(list) == 0 {
		t.Fatalf("embedded languages: %d, %v", len(list), err)
	}
	if len(Languages()) != len(list) {
		t.Error("Languages disagrees with the embedded table")
	}
}

func TestRecipeListIsStable(t *testing.T) {
	first, second := RecipeList(), RecipeList()
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("recipes: %d then %d", len(first), len(second))
	}
}

func TestSymlinkedInstructionFileErrorSaysWhatToDo(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.md")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, agentsPath)); err != nil {
		t.Skip("symlinks unavailable")
	}
	_, err := Instructions(dir, "", nil, true)
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("error = %v", err)
	}
	if lines := strings.Join(failure.Lines(err), "\n"); !strings.Contains(lines, "hint: replace the link") {
		t.Errorf("rendered error lacks the remedy:\n%s", lines)
	}
}

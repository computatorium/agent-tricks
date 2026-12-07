package project

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestDiscoverPolyglotWorktree(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{
		"go.work", "server/go.mod", "server/src/main.go", "site/tsconfig.build.json",
		"site/package.json", "site/src/style.css", "node_modules/dep/Cargo.toml",
		"other-worktree/.git", "other-worktree/build.zig",
	} {
		projectFixture(t, dir, path, "")
	}
	projectFixture(t, dir, ".git", "gitdir: /elsewhere/worktrees/fixture\n")
	packages, err := Discover(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{".": {"Go"}, "server": {"Go"}, "site": {"TypeScript", "JavaScript", "CSS"}}
	if got := languageNames(packages); !reflect.DeepEqual(got, want) {
		t.Fatalf("packages = %v, want %v", got, want)
	}
	nested, err := Discover(filepath.Join(dir, "server", "src"), "")
	if err != nil {
		t.Fatal(err)
	}
	want = map[string][]string{"..": {"Go"}, "../..": {"Go"}}
	if got := languageNames(nested); !reflect.DeepEqual(got, want) {
		t.Fatalf("nested packages = %v, want %v", got, want)
	}
}

func TestRegisterLanguagePreservesConcurrentEntries(t *testing.T) {
	dir := t.TempDir()
	custom := LanguageSpec{Name: "Oli", Aliases: []string{"olitest"}, Markers: []string{"oli.toml"}, Extensions: []string{".oli"},
		Build: "oli build", Format: "oli fmt", Test: "oli test", Lint: "oli lint", Bench: "oli bench"}
	var wg sync.WaitGroup
	for _, lang := range []LanguageSpec{custom, {Name: "Example", Markers: []string{"example.project"}}} {
		wg.Go(func() {
			if err := RegisterLanguage(dir, lang); err != nil {
				t.Errorf("register %s: %v", lang.Name, err)
			}
		})
	}
	wg.Wait()
	if got, err := LanguageByName(dir, "OLITEST"); err != nil || !reflect.DeepEqual(got, custom) {
		t.Fatalf("custom language = %+v, err = %v", got, err)
	}
	if _, err := LanguageByName(dir, "Example"); err != nil {
		t.Fatal(err)
	}
	projectFixture(t, dir, "packages/oli/oli.toml", "")
	projectFixture(t, dir, "packages/example/example.project", "")
	got, err := Discover(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"packages/oli": {"Oli"}, "packages/example": {"Example"}}
	if got := languageNames(got); !reflect.DeepEqual(got, want) {
		t.Fatalf("packages = %v, want %v", got, want)
	}
	diff, err := Instructions(dir, "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{custom.Build, custom.Format, custom.Test, custom.Lint, custom.Bench} {
		if !strings.Contains(diff, cmd) {
			t.Errorf("instruction preview omitted %q", cmd)
		}
	}
	if err := RegisterLanguage(dir, LanguageSpec{Name: "Collision", Aliases: []string{"go"}}); err == nil {
		t.Error("registered conflicting alias")
	}
}

func TestInstructionsPreviewAndConcurrentRefresh(t *testing.T) {
	dir := t.TempDir()
	prefix := "# Handwritten\r\n\r\n```html\r\n" + begin + "\r\n" + end + "\r\n```\r\n\r\n"
	suffix := "\r\n\r\nKeep this line verbatim."
	original := prefix + begin + "\r\nOld check.\r\n" + end + suffix
	projectFixture(t, dir, agentsPath, original)
	projectFixture(t, dir, "go.mod", "module test\n")
	projectFixture(t, dir, ".github/workflows/test.yml", "")
	path := filepath.Join(dir, agentsPath)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	rules := []string{"Check fixtures byte for byte."}
	preview, err := Instructions(dir, "", rules, false)
	if err != nil || !strings.Contains(preview, "-Old check.") || !strings.Contains(preview, "+- "+rules[0]) {
		t.Fatalf("preview %q, err = %v", preview, err)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatal("preview changed the instruction file")
	}
	if _, err := os.Stat(filepath.Join(dir, ".ax")); !os.IsNotExist(err) {
		t.Fatalf("preview created state: %v", err)
	}
	results := make(chan string, 8)
	var wg sync.WaitGroup
	for range cap(results) {
		wg.Go(func() {
			got, err := Instructions(dir, "", rules, true)
			if err != nil {
				t.Error(err)
			}
			results <- got
		})
	}
	wg.Wait()
	close(results)
	var changes int
	for result := range results {
		if result == preview {
			changes++
		} else if result != "AGENTS.md is current\n" {
			t.Errorf("unexpected concurrent result %q", result)
		}
	}
	if changes != 1 {
		t.Errorf("got %d writes, want one", changes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.HasPrefix(got, prefix) || !strings.HasSuffix(got, suffix) || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("refresh changed handwritten content or line endings: %q", got)
	}
	if !strings.Contains(got, "go test ./...") || !strings.Contains(got, ".github/workflows/test.yml") {
		t.Fatalf("refresh missed local checks: %q", got)
	}
	st, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatalf("refresh changed file mode: %v, %v", st, err)
	}
}

func TestInstructionsRejectMalformedMarkerAndSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, agentsPath)
	original := "# Handwritten\n" + begin + "\nwithout an end marker\n"
	projectFixture(t, dir, agentsPath, original)
	if _, err := Instructions(dir, "", nil, true); err == nil {
		t.Fatal("refreshed unmatched marker")
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Fatal("changed malformed file")
	}
	destination := filepath.Join(t.TempDir(), agentsPath)
	projectFixture(t, filepath.Dir(destination), agentsPath, "outside\n")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(destination, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := Instructions(dir, "", nil, true); err == nil {
		t.Fatal("refreshed symlink")
	}
	if got, _ := os.ReadFile(destination); string(got) != "outside\n" {
		t.Fatal("changed symlink target")
	}
}

func projectFixture(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func languageNames(packages []Package) map[string][]string {
	out := make(map[string][]string)
	for _, p := range packages {
		for _, l := range p.Languages {
			out[p.Path] = append(out[p.Path], l.Name)
		}
	}
	return out
}

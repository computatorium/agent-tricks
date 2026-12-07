package host

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func stageFiles(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.Contains(d.Name(), ".ax-stage") {
			found = append(found, path)
		}
		return nil
	})
	return found
}

func TestPublishLeavesNoStageFiles(t *testing.T) {
	dir := tempDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	p := integration{files: map[string]string{"a/one": "1", "a/two": "2"}, manifest: "a/manifest"}
	if _, err := publish(root, p, []string{"a/one", "a/two"}, ""); err != nil {
		t.Fatal(err)
	}
	if left := stageFiles(t, dir); len(left) != 0 {
		t.Fatalf("stage files left after success: %v", left)
	}
	// A second publish collides with the files already there and must clean up its stages too.
	if _, err := publish(root, p, []string{"a/one", "a/two"}, ""); err == nil {
		t.Fatal("publish replaced existing files")
	}
	if left := stageFiles(t, dir); len(left) != 0 {
		t.Fatalf("stage files left after failure: %v", left)
	}
	for name, want := range map[string]string{"a/one": "1", "a/two": "2"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", name, data, err)
		}
	}
}

func TestLinkOrCopyFallsBackWhenLinksAreUnavailable(t *testing.T) {
	dir := tempDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	// A missing staged file makes Link fail with an error other than "exists", as a file
	// system without hard links does; the contents must still be published.
	if err := linkOrCopy(root, "missing-stage", "out", "contents"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "out")); string(data) != "contents" {
		t.Fatalf("out = %q", data)
	}
	if err := linkOrCopy(root, "missing-stage", "out", "other"); err == nil {
		t.Fatal("replaced an existing file")
	}
}

func TestCursorInstallAndSessionsHonourConfigDir(t *testing.T) {
	isolateHome(t)
	dir := tempDir(t)
	t.Setenv("CURSOR_CONFIG_DIR", dir)
	if _, err := Install("cursor", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "ax", "SKILL.md")); err != nil {
		t.Fatalf("skill not installed under CURSOR_CONFIG_DIR: %v", err)
	}
	if _, err := Remove("cursor", ""); err != nil {
		t.Fatal(err)
	}
}

func TestCursorOverlayKeepsSignIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	from, to := tempDir(t), tempDir(t)
	writeTestFile(t, filepath.Join(from, "auth.json"), `{"token":"x"}`)
	linkCursorAuth(from, to)
	if data, err := os.ReadFile(filepath.Join(to, "auth.json")); err != nil || string(data) != `{"token":"x"}` {
		t.Fatalf("overlay auth = %q, %v", data, err)
	}
}

func TestConfigDirsFollowTheHarnessEnvironment(t *testing.T) {
	isolateHome(t)
	dir := tempDir(t)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	dirs, err := ConfigDirs("claude")
	if err != nil || len(dirs) != 1 || dirs[0] != dir {
		t.Fatalf("claude config dirs = %v, %v", dirs, err)
	}
	if _, err := ConfigDirs("nonesuch"); err == nil {
		t.Fatal("unknown harness accepted")
	}
}

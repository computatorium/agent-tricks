package testenv

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

func TestMainConfinesTheProcess(t *testing.T) {
	Check(t)
	for _, name := range cleared {
		if value, set := os.LookupEnv(name); set {
			t.Errorf("%s is still set to %q", name, value)
		}
	}
}

// Every package that has tests runs them through Main, so none can be added
// that reaches the real home directory by forgetting to.
func TestEveryPackageWithTestsIsIsolated(t *testing.T) {
	root := filepath.Join("..", "..")
	tested, isolated := map[string]bool{}, map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tested[filepath.Dir(path)] = true
		if strings.Contains(string(data), "testenv.Main(m") {
			isolated[filepath.Dir(path)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tested) < 20 {
		t.Fatalf("found only %d packages with tests under %s", len(tested), root)
	}
	for dir := range tested {
		if !isolated[dir] && filepath.Base(dir) != "testenv" {
			t.Errorf("%s has tests and no TestMain that calls testenv.Main", dir)
		}
	}
}

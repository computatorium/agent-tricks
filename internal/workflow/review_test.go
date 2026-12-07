package workflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewCapturesWorkingTree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	isolateEnvironment(t)
	ctx := t.Context()
	dir := t.TempDir()
	if _, e := git(ctx, dir, nil, "init", "-q"); e != nil {
		t.Fatal(e)
	}
	old := strings.Repeat("deleted context\n", 3000)
	p := filepath.Join(dir, "item")
	if e := os.WriteFile(p, []byte(old), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := git(ctx, dir, nil, "add", "."); e != nil {
		t.Fatal(e)
	}
	if _, e := git(ctx, dir, nil, "commit", "-qm", "fixture"); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(p, 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "new"), []byte("new file\n"), 0644); e != nil {
		t.Fatal(e)
	}
	d, note, clean, e := reviewWorkspace(ctx, dir, t.TempDir(), "", false)
	if e != nil {
		t.Fatal(e)
	}
	defer clean()
	if !strings.Contains(note, "inline budget") {
		t.Fatal("expected a bounded prompt")
	}
	files, e := filepath.Glob(filepath.Join(d, ".ax-review-*.diff"))
	if e != nil || len(files) != 1 {
		t.Fatalf("review files %v: %v", files, e)
	}
	patch, e := os.ReadFile(files[0])
	if e != nil || strings.Count(string(patch), "-deleted context") != 3000 || !strings.Contains(string(patch), "+new file") {
		t.Fatalf("incomplete review artifact of %d bytes, %v", len(patch), e)
	}
}

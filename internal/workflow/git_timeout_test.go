package workflow

import (
	"agenttricks/internal/failure"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A stuck git command is stopped at gitTimeout instead of hanging a run.
func TestGitTimesOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as git")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := gitTimeout
	gitTimeout = 200 * time.Millisecond
	defer func() { gitTimeout = old }()
	start := time.Now()
	_, err := git(t.Context(), t.TempDir(), nil, "status")
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > 10*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestNonGitDirectoryGetsGuidance(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	_, err := repositoryRoot(t.Context(), t.TempDir())
	if said := strings.Join(failure.Lines(err), "\n"); err == nil || !strings.Contains(said, "is not a git repository") || !strings.Contains(said, "hint: git init") {
		t.Fatalf("err %v", err)
	}
}

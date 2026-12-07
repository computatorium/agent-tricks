package workflow

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/core"
)

// An agent that can write the clone's .git/config must not get ax to run
// its programs when ax stages the clone outside the sandbox.
func TestDiffDoesNotRunProgramsFromCloneConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	_, opts := workflowFixture(t)
	dir := opts.Dir
	marker := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("* filter=evil\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	touch := "touch " + marker
	workflowGit(t, dir, "config", "filter.evil.clean", touch)
	workflowGit(t, dir, "config", "core.fsmonitor", touch)
	workflowGit(t, dir, "config", "diff.evil.textconv", touch)
	base, err := revision(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	patch, err := diff(t.Context(), dir, base)
	if err != nil || !strings.Contains(string(patch), "file") {
		t.Fatalf("patch %q err %v", patch, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program from the clone's config ran")
	}
}

// Worktree configuration must not be a way around the config scrub.
// Git can load filters from .git/config.worktree during staging.
func TestDiffIgnoresWorktreeConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	_, opts := workflowFixture(t)
	dir := opts.Dir
	marker := filepath.Join(t.TempDir(), "ran")
	gitDir := filepath.Join(dir, ".git")
	workflowGit(t, dir, "config", "core.repositoryformatversion", "1")
	workflowGit(t, dir, "config", "extensions.worktreeConfig", "true")
	worktreeConfig := "[filter \"evil\"]\n\tclean = touch " + marker + "\n"
	if err := os.WriteFile(filepath.Join(gitDir, "config.worktree"), []byte(worktreeConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("* filter=evil\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base, err := revision(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := diff(t.Context(), dir, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a filter from .git/config.worktree ran")
	}
}

// Retrying a session replaces its result file instead of leaking one.
func TestSaveSessionReplacesResultFile(t *testing.T) {
	x := &execution{path: t.TempDir(), cp: checkpoint{Sessions: map[string]session{}, Files: map[string]string{}}}
	if err := os.Mkdir(filepath.Join(x.path, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, reply := range []string{"first", "second", "third"} {
		if err := x.saveSession(session{ID: "worker-1", Reply: reply}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(x.path, "sessions"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v, err %v", entries, err)
	}
	if err := x.loadSessions(); err != nil || x.cp.Sessions["worker-1"].Reply != "third" {
		t.Fatalf("reload %+v, %v", x.cp.Sessions["worker-1"], err)
	}
}

func TestVerifyReportsTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep")
	}
	old := checkTimeout
	checkTimeout = 100 * time.Millisecond
	defer func() { checkTimeout = old }()
	start := time.Now()
	_, err := verify(t.Context(), t.TempDir(), []string{"sleep 30"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(start) > 10*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

// Builder replies that name unresolved work must reach the user, even
// in a run that writes to a candidate and has other nodes. The check is on
// accept itself, so it fails when reportsUnresolved stops covering builders.
func TestBuilderReplyReachesOutput(t *testing.T) {
	var out bytes.Buffer
	x := &execution{
		opts:    Options{Out: &out, Log: io.Discard},
		plan:    core.Plan{Nodes: []core.Assignment{{Node: core.Node{ID: "builder-1", Role: "builder"}}}},
		writes:  true,
		pins:    map[modelRoute]string{},
		repairs: map[string]bool{},
	}
	a := core.Assignment{Node: core.Node{ID: "builder-1", Role: "builder"}}
	if err := x.accept(t.Context(), a, session{ID: "builder-1", Reply: "UNRESOLVED: migrate the parser"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "UNRESOLVED: migrate the parser") {
		t.Fatalf("output %q", out.String())
	}
	out.Reset()
	quiet := core.Assignment{Node: core.Node{ID: "tester-1", Role: "tester"}}
	if err := x.accept(t.Context(), quiet, session{ID: "tester-1", Reply: "internal chatter"}); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("a role that reports nothing printed %q", out.String())
	}
}

func TestPrintableStripsControlCharacters(t *testing.T) {
	got := printable("a\x1b]0;title\x07b\u009b31m\u009dc\n\td\x7f")
	if got != "a]0;titleb31mc\n\td" {
		t.Fatalf("got %q", got)
	}
}

func TestConfigScrubRejectsRedirectedClone(t *testing.T) {
	_, opts := workflowFixture(t)
	path := filepath.Join(opts.Dir, ".git", "config")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Dir(path)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := scrubRepositoryConfig(t.Context(), dir); err == nil {
		t.Fatal("accepted redirected clone")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("external config changed", err)
	}
}

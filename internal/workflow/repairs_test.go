package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
)

func TestDirectRepairRequiresExplicitClearRereview(t *testing.T) {
	store, opts := workflowFixture(t)
	plan := workflowPlan(t, core.Request{Shape: ".x1", Workflow: "fix", Task: "repair word", Phases: []string{"review"}})
	run := record.Run{ID: "direct-repair", Host: opts.Host}
	reviews := 0
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		switch {
		case strings.Contains(req.Prompt, "(orchestrator)"):
			_, err := io.WriteString(out, `{"assignments":{"fixer-1":"fix word"}}`)
			return err
		case strings.Contains(req.Prompt, "(fixer)"):
			return os.WriteFile(filepath.Join(req.Dir, "word"), []byte("hello\n"), 0644)
		default:
			reviews++
			answers := []string{`{"findings":["word is missing"]}`, `{"findings":[null]}`, `{"findings":["  "]}`, `{"findings":[]}`}
			if reviews > len(answers) {
				return errors.New("unexpected new review")
			}
			_, err := io.WriteString(out, answers[reviews-1])
			return err
		}
	}
	for range 2 {
		err := execute(t.Context(), plan, store, &run, opts, call)
		if err == nil || !strings.Contains(err.Error(), "blank or null finding") || run.Patch != "" ||
			len(run.Findings) != 1 || run.Findings[0] != "word is missing" {
			t.Fatalf("malformed re-review cleared finding: err %v, run %+v", err, run)
		}
	}
	if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
		t.Fatal(err)
	}
	if reviews != 4 || run.Patch == "" || len(run.Findings) != 0 {
		t.Fatalf("clear direct repair: reviews %d, run %+v", reviews, run)
	}
}

func TestReviewCaptureExcludesPrivateStateAndKeepsPublicFiles(t *testing.T) {
	_, opts := workflowFixture(t)
	state := filepath.Join(opts.Dir, "private state")
	t.Setenv("AX_STATE_DIR", state)
	store := record.Store{Dir: filepath.Join(state, "this-project")}
	for _, dir := range []string{store.Dir, filepath.Join(state, "other-project")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "old-transcript"), []byte("PRIVATE TRANSCRIPT FIXTURE"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(opts.Dir, "public"), []byte("review this\n"), 0644); err != nil {
		t.Fatal(err)
	}
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "review", Task: "inspect working tree"})
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		p := filepath.Join(req.Dir, "private state")
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) || strings.Contains(req.Prompt, "PRIVATE TRANSCRIPT FIXTURE") {
			t.Errorf("private state leaked into review: %s: %v", p, err)
		}
		if b, err := os.ReadFile(filepath.Join(req.Dir, "public")); err != nil || string(b) != "review this\n" {
			t.Errorf("review lost untracked input: %q, %v", b, err)
		}
		_, err := io.WriteString(out, `{"findings":[]}`)
		return err
	}
	run := record.Run{ID: "private-state", Host: opts.Host}
	if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "add", "--", "private state/other-project/old-transcript")
	next := record.Run{ID: "tracked-state", Host: opts.Host}
	if err := execute(t.Context(), plan, store, &next, opts, func(context.Context, host.Request, io.Writer, io.Writer) error {
		t.Error("host opened a checkout with tracked private state")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "private ax state is tracked") {
		t.Fatalf("tracked private state should be rejected, got %v", err)
	}
}

func TestApplyKeepsRepositoryPathAndReviewedBytes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not support names with a trailing space")
	}
	_, base := workflowFixture(t)
	root := t.TempDir()
	neighbor, selected := filepath.Join(root, "repo"), filepath.Join(root, "repo ")
	for _, dir := range []string{neighbor, selected} {
		if _, err := clone(t.Context(), base.Dir, dir, false); err != nil {
			t.Fatal(err)
		}
	}
	checkout, err := repositoryRoot(t.Context(), selected)
	if err != nil || filepath.Base(checkout) != "repo " {
		t.Fatalf("resolved %q: %v", checkout, err)
	}
	workflowGit(t, selected, "config", "apply.whitespace", "fix")
	p := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "add hard break"})
	a := p.Root
	head, err := revision(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	payload := "diff --git a/markdown b/markdown\nnew file mode 100644\n--- /dev/null\n+++ b/markdown\n@@ -0,0 +1 @@\n+hard break  "
	call := func(_ context.Context, _ host.Request, out, _ io.Writer) error {
		_, err := io.WriteString(out, payload)
		return err
	}
	x := execution{plan: p, opts: base, work: selected, path: t.TempDir(), cp: checkpoint{Base: head}, writes: true, canWrite: false, call: call}
	s, err := x.assignment(t.Context(), a, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := combine(t.Context(), x.work, s.Patch, a.ID); err != nil {
		t.Fatal(err)
	}
	checked, err := git(t.Context(), x.work, nil, "show", "HEAD:markdown")
	if err != nil || string(checked) != "hard break  \n" {
		t.Fatalf("patch transport changed checked bytes: %q, %v", checked, err)
	}
	// Restore the initial revision before staging its candidate patch.
	workflowGit(t, selected, "reset", "--hard", head)
	patch := filepath.Join(t.TempDir(), "candidate.patch")
	if err := os.WriteFile(patch, s.Patch, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Apply(t.Context(), selected, head, patch); err != nil {
		t.Fatal(err)
	}
	staged, err := git(t.Context(), selected, nil, "show", ":markdown")
	if err != nil || string(staged) != string(checked) {
		t.Fatalf("staged bytes changed: %q vs %q, %v", staged, checked, err)
	}
	if status, err := git(t.Context(), neighbor, nil, "status", "--porcelain"); err != nil || len(status) != 0 {
		t.Fatalf("sibling checkout changed: %q, %v", status, err)
	}
}

func TestApplyHoldsSavedHEADDuringStagingAndRejectsMovedBase(t *testing.T) {
	_, opts := workflowFixture(t)
	ctx := t.Context()
	base, err := revision(ctx, opts.Dir)
	if err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "commit", "-qm", "unrelated", "--allow-empty")
	other, err := revision(ctx, opts.Dir)
	if err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "update-ref", "refs/heads/alternate", other)
	workflowGit(t, opts.Dir, "reset", "--hard", base)
	if err := withPinnedHEAD(ctx, opts.Dir, base, func() error {
		if _, err := git(ctx, opts.Dir, nil, "update-ref", "HEAD", other); err == nil {
			return errors.New("concurrent update moved HEAD during staging")
		}
		if _, err := git(ctx, opts.Dir, nil, "symbolic-ref", "HEAD", "refs/heads/alternate"); err == nil {
			return errors.New("concurrent branch switch moved HEAD during staging")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "update-ref", "HEAD", other)
	if err := withPinnedHEAD(ctx, opts.Dir, base, func() error {
		t.Error("staging ran after HEAD moved")
		return nil
	}); err == nil {
		t.Fatal("staging allowed an intervening commit")
	}
	if head, err := revision(ctx, opts.Dir); err != nil || head != other {
		t.Fatalf("changed current base %q: %v", head, err)
	}
}

func TestWriteWorkflowWorksWithUnprefixedGitDefaults(t *testing.T) {
	store, opts := workflowFixture(t)
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[diff]\n\tnoprefix = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "new root file"})
	r := record.Run{ID: "no-prefix", Host: opts.Host}
	call := func(_ context.Context, req host.Request, _, _ io.Writer) error {
		return os.WriteFile(filepath.Join(req.Dir, "root-file"), []byte("content\n"), 0600)
	}
	if err := execute(t.Context(), plan, store, &r, opts, call); err != nil {
		t.Fatal(err)
	}
	patch, err := os.ReadFile(r.Patch)
	if err != nil || !strings.Contains(string(patch), "diff --git a/root-file b/root-file") {
		t.Fatalf("patch lacks safe prefixes: %q, %v", patch, err)
	}
}

func TestReviewCaptureStagedGitlinkAndDirectoryReplacement(t *testing.T) {
	_, opts := workflowFixture(t)
	ctx := t.Context()
	old, err := revision(ctx, opts.Dir)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(opts.Dir, "item")
	if err := os.Mkdir(p, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "old"), []byte("remove\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "add", "item")
	workflowGit(t, opts.Dir, "update-index", "--add", "--cacheinfo", "160000,"+old+",external")
	workflowGit(t, opts.Dir, "commit", "-qm", "source")
	head, err := revision(ctx, opts.Dir)
	if err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "update-index", "--cacheinfo", "160000,"+head+",external")
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("replacement\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, note, clean, err := reviewWorkspace(ctx, opts.Dir, t.TempDir(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	if pin, err := git(ctx, dir, nil, "rev-parse", ":external"); err != nil || strings.TrimSpace(string(pin)) != head {
		t.Fatalf("captured gitlink %q: %v", pin, err)
	}
	for _, expected := range []string{"+Subproject commit " + head, "-Subproject commit " + old, "a/item/old", "+replacement"} {
		if !strings.Contains(note, expected) {
			t.Errorf("review patch omitted %q", expected)
		}
	}
}

func TestRunCountsStartedSessionsWithPreflightFailures(t *testing.T) {
	store, opts := workflowFixture(t)
	opts.ReadOnly = true
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "test matched sessions"})
	for i, tc := range []struct {
		started bool
		fail    bool
		want    int
	}{
		{false, true, 0}, {true, true, 1}, {true, false, 1},
	} {
		id := fmt.Sprintf("session-%d", i)
		r := record.Run{ID: id, Host: opts.Host}
		call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
			if tc.started {
				req.OnStart()
			}
			if tc.fail {
				return errors.New("controlled error")
			}
			_, err := io.WriteString(out, "completed")
			return err
		}
		if err := execute(t.Context(), plan, store, &r, opts, call); (err != nil) != tc.fail {
			t.Fatalf("%s: %v", id, err)
		}
		st, err := store.Read()
		if err != nil {
			t.Fatal(err)
		}
		saved, err := st.Find(id)
		if err != nil || saved.Calls != tc.want {
			t.Fatalf("%s recorded %d sessions, want %d: %v", id, saved.Calls, tc.want, err)
		}
	}
}

func TestSecondVerdictPreservesSameCandidateFinding(t *testing.T) {
	x := execution{opts: Options{Out: io.Discard, Log: io.Discard}, repairs: map[string]bool{"fixer-1": true, "fixer-2": true}, findings: []string{"prior candidate"}, priorFindings: 1}
	for i, reply := range []string{`{"findings":["current defect"]}`, `{"findings":[]}`} {
		a := core.Assignment{Node: core.Node{ID: fmt.Sprintf("reviewer-%d", i+1), After: fmt.Sprintf("fixer-%d", i+1), Role: "reviewer", Phase: "re-review"}}
		if err := x.accept(t.Context(), a, session{Reply: reply}); err != nil {
			t.Fatal(err)
		}
	}
	if len(x.findings) != 1 || x.findings[0] != "current defect" {
		t.Fatal(x.findings)
	}
}

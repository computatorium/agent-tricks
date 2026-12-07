package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
	"agenttricks/internal/settings"
)

func workflowFixture(t *testing.T) (record.Store, Options) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	isolateEnvironment(t)
	bin := t.TempDir()
	name := "codex"
	if os.PathSeparator == '\\' {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), nil, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	workflowGit(t, dir, "init", "-q")
	workflowGit(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	return record.Store{Dir: t.TempDir()}, Options{Dir: dir, Host: "codex", Out: io.Discard, Log: io.Discard}
}

func workflowGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := git(t.Context(), dir, nil, args...); err != nil {
		t.Fatal(err)
	}
}

func workflowPlan(t *testing.T, request core.Request) core.Plan {
	t.Helper()
	plan, err := core.Build(request, settings.Default())
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func TestRepairResumesAtFinding(t *testing.T) {
	ctx := t.Context()
	store, opts := workflowFixture(t)
	const check = "git grep -q -e ^hello$ -- word"
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "write greeting", Phases: []string{"review", "fix", "integrate"}, Checks: []string{check}})
	r := record.Run{ID: "test-run", Host: opts.Host}
	n := 0
	reviews := 0
	call := func(ctx context.Context, req host.Request, out, log io.Writer) error {
		n++
		switch {
		case strings.Contains(req.Prompt, "(reviewer)"):
			reviews++
			if !req.ReadOnly {
				t.Error("reviewer can write")
			}
			if reviews == 1 {
				if !strings.Contains(req.Prompt, fmt.Sprintf("Checks at this candidate: check %q failed", check)) {
					t.Error("first reviewer did not see the failing check")
				}
				io.WriteString(out, `{"findings":["file says bye; expected hello"]}`)
			} else {
				if !strings.Contains(req.Prompt, "Checks at this candidate: passed") {
					t.Error("fresh reviewer did not see the passing check")
				}
				io.WriteString(out, `{"findings":[]}`)
			}
		case strings.Contains(req.Prompt, "(fixer)"):
			return os.WriteFile(filepath.Join(req.Dir, "word"), []byte("hello\n"), 0644)
		case strings.Contains(req.Prompt, "(builder)"):
			return os.WriteFile(filepath.Join(req.Dir, "word"), []byte("bye\n"), 0644)
		default:
			io.WriteString(out, "verified")
		}
		return nil
	}
	err := execute(ctx, plan, store, &r, opts, call)
	if err == nil || !strings.Contains(err.Error(), "requires a decision") {
		t.Fatalf("first run: %v", err)
	}
	if n != 2 {
		t.Fatalf("started %d sessions before decision", n)
	}
	opts.AcceptFindings = true
	opts.RoleEnabled = func(role string) bool { return role != "fixer" }
	if err = execute(ctx, plan, store, &r, opts, call); err == nil || !strings.Contains(err.Error(), "role fixer is disabled") || n != 2 {
		t.Fatalf("disabled fixer launched on resume: err = %v, calls = %d", err, n)
	}
	opts.RoleEnabled = nil
	if err = execute(ctx, plan, store, &r, opts, call); err != nil {
		t.Fatal(err)
	}
	if reviews != 2 || n != 5 {
		t.Fatalf("reviews %d calls %d", reviews, n)
	}
	if r.Patch == "" || !slices.Equal(r.Checks, []string{check}) {
		t.Fatal(r)
	}
	if _, err = os.Stat(filepath.Join(opts.Dir, "word")); !os.IsNotExist(err) {
		t.Fatal("original worktree changed", err)
	}
	if err = Apply(ctx, opts.Dir, r.Base, r.Patch); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(opts.Dir, "word"))
	if err != nil || string(got) != "hello\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err = Apply(ctx, opts.Dir, r.Base, r.Patch); err == nil {
		t.Fatal("applied the same patch twice")
	}
}

func TestIntegrationReviewUsesSourcePatch(t *testing.T) {
	for _, tc := range []struct {
		name, editor, reviewer, skipped string
		legacy                          bool
	}{
		{name: "named source", editor: "integrator-1", reviewer: "reviewer-1", skipped: "reviewer-2"},
		{name: "legacy condition", editor: "integrator-2", reviewer: "reviewer-2", skipped: "reviewer-1", legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, opts := workflowFixture(t)
			plan := workflowPlan(t, core.Request{Shape: "2", Workflow: "integrate", Task: "integrate changes"})
			for i := range plan.Nodes {
				node := &plan.Nodes[i]
				if node.Phase != "integration-review" {
					continue
				}
				if tc.legacy {
					node.After = ""
				} else {
					node.Condition = "The linked integration changes the candidate."
				}
			}
			call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
				switch {
				case strings.Contains(req.Prompt, tc.editor+" (integrator)"):
					return os.WriteFile(filepath.Join(req.Dir, "combined"), []byte("integrated\n"), 0644)
				case strings.Contains(req.Prompt, "(reviewer)"):
					got, err := os.ReadFile(filepath.Join(req.Dir, "combined"))
					if err != nil || string(got) != "integrated\n" || !req.ReadOnly {
						return fmt.Errorf("review of integration received %q, %v, read-only=%t", got, err, req.ReadOnly)
					}
					_, err = io.WriteString(out, `{"findings":[]}`)
					return err
				default:
					_, err := io.WriteString(out, `{"assignments":{"integrator-1":"first scope","integrator-2":"second scope"}}`)
					return err
				}
			}
			r := record.Run{ID: "test-integrate", Host: opts.Host}
			if err := execute(t.Context(), plan, store, &r, opts, call); err != nil {
				t.Fatal(err)
			}
			if _, ok := r.ModelsUsed[tc.reviewer]; !ok {
				t.Errorf("review after %s did not run", tc.editor)
			}
			if _, ok := r.ModelsUsed[tc.skipped]; ok {
				t.Errorf("%s ran after an integration without edits", tc.skipped)
			}
		})
	}
}

func TestWorkerConflictRetryKeepsAcceptedPrefixAndBinding(t *testing.T) {
	ctx := t.Context()
	store, opts := workflowFixture(t)
	path := filepath.Join(opts.Dir, "word")
	if err := os.WriteFile(path, []byte("base\n"), 0644); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, opts.Dir, "add", "word")
	workflowGit(t, opts.Dir, "commit", "-qm", "word")
	plan := workflowPlan(t, core.Request{Shape: "2", Workflow: "build", Task: "edit word"})
	planned := plan.Nodes[0].Model
	const observed, reportedEffort = "gpt-6-luna-2026-11-01", "high"
	var firstCalls, secondCalls atomic.Int32
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		file := filepath.Join(req.Dir, "word")
		switch {
		case strings.Contains(req.Prompt, "builder-1 (builder)"):
			firstCalls.Add(1)
			req.OnUsage(host.Usage{ModelID: observed, Effort: reportedEffort})
			return os.WriteFile(file, []byte("first\n"), 0644)
		case strings.Contains(req.Prompt, "builder-2 (builder)"):
			got, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if secondCalls.Add(1) == 1 {
				if req.Model != planned.ID || string(got) != "base\n" {
					return fmt.Errorf("initial peer saw model %q and file %q", req.Model, got)
				}
				req.OnUsage(host.Usage{ModelID: "discarded-model", Effort: "low"})
				return os.WriteFile(file, []byte("second\n"), 0644)
			}
			if req.Model != observed || req.Effort != planned.NativeEffort || string(got) != "first\n" {
				return fmt.Errorf("retried peer saw model %q, effort %q, and file %q", req.Model, req.Effort, got)
			}
			return os.WriteFile(file, []byte("first\nsecond\n"), 0644)
		default:
			_, err := io.WriteString(out, `{"assignments":{"builder-1":"first edit","builder-2":"second edit"}}`)
			return err
		}
	}
	r := record.Run{ID: "test-conflict", Host: opts.Host}
	if err := execute(ctx, plan, store, &r, opts, call); err == nil || !strings.Contains(err.Error(), "builder-2 conflicts") {
		t.Fatalf("expected second builder's patch conflict, got %v", err)
	}
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	r, err = state.Find(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Progress["builder-1"].State != record.StepDone || r.Progress["builder-2"].State != record.StepPending {
		t.Fatalf("a stopped run must record which assignments are done: %+v", r.Progress)
	}
	if left := r.Remaining([]string{"builder-1", "builder-2"}); len(left) != 1 || left[0] != "builder-2" {
		t.Fatalf("remaining after the stop: %v", left)
	}
	first := r.ModelsUsed["builder-1"]
	if first.ID != planned.ID || first.SentModel != planned.ID || first.ReportedModel != observed || first.ReportedEffort != reportedEffort {
		t.Fatalf("stopped receipt has wrong binding: %+v", first)
	}
	if _, ok := r.ModelsUsed["builder-2"]; ok {
		t.Fatal("stopped receipt retained the discarded worker's binding")
	}
	if !(record.Filter{Role: "builder", Model: observed}).Matches(r) || (record.Filter{Role: "builder", Model: "discarded-model"}).Matches(r) {
		t.Fatalf("run filters did not distinguish accepted and discarded reports: %v", r.Roles)
	}
	if err := execute(ctx, plan, store, &r, opts, call); err != nil {
		t.Fatal(err)
	}
	if firstCalls.Load() != 1 || secondCalls.Load() != 2 {
		t.Fatalf("builder calls = %d, %d", firstCalls.Load(), secondCalls.Load())
	}
	second := r.ModelsUsed["builder-2"]
	if second.ID != planned.ID || second.SentModel != observed || second.ReportedModel != "" || second.ReportedEffort != "" {
		t.Fatalf("resumed receipt has wrong binding: %+v", second)
	}
	state, err = store.Read()
	if err != nil {
		t.Fatal(err)
	}
	filter := record.ContextFilter{Run: r.ID, Session: "builder-1", Model: observed, Kind: "binding"}
	i := slices.IndexFunc(state.Contexts, filter.Matches)
	if i < 0 {
		t.Fatal("could not find completed binding by its observed model")
	}
	var binding record.Binding
	if err := json.Unmarshal([]byte(state.Contexts[i].Text), &binding); err != nil || binding.ReportedEffort != reportedEffort {
		t.Fatalf("context binding = %+v, err = %v", binding, err)
	}
	if err := Apply(ctx, opts.Dir, r.Base, r.Patch); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "first\nsecond\n" {
		t.Fatalf("merged file = %q, err = %v", got, err)
	}
}

func TestReadOnlyReviewRetainsSnapshotAcrossResume(t *testing.T) {
	ctx := t.Context()
	store, opts := workflowFixture(t)
	root := opts.Dir
	opts.Dir = filepath.Join(root, "nested")
	opts.ReadOnly = true
	if err := os.Mkdir(opts.Dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(opts.Dir, "word")
	if err := os.WriteFile(file, []byte("base\n"), 0644); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, root, "add", "nested/word")
	workflowGit(t, root, "commit", "-qm", "word")
	if err := os.WriteFile(file, []byte("snapshot\n"), 0644); err != nil {
		t.Fatal(err)
	}
	const check = "git grep -q -e ^snapshot$ -- word"
	plan := workflowPlan(t, core.Request{Shape: "2", Workflow: "review", Task: "review selected directory", Checks: []string{check}})
	transient := errors.New("transient review error")
	var firstCalls, secondCalls atomic.Int32
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		got, err := os.ReadFile(filepath.Join(req.Dir, "word"))
		if err != nil || string(got) != "snapshot\n" || !req.ReadOnly || req.Dir == opts.Dir {
			return fmt.Errorf("input = %q, err = %v, read-only = %t, directory = %s", got, err, req.ReadOnly, req.Dir)
		}
		if !strings.Contains(req.Prompt, "(reviewer)") {
			_, err = io.WriteString(out, `{"assignments":{"reviewer-1":"check input","reviewer-2":"check evidence"}}`)
			return err
		}
		if !strings.Contains(req.Prompt, "Checks at this candidate: passed") || !strings.Contains(req.Prompt, "+snapshot") {
			return errors.New("reviewer did not see passing check evidence and the captured dirty diff")
		}
		if strings.Contains(req.Prompt, "reviewer-1 (reviewer)") {
			firstCalls.Add(1)
		} else if secondCalls.Add(1) == 1 {
			return transient
		}
		_, err = io.WriteString(out, `{"findings":[]}`)
		return err
	}
	r := record.Run{ID: "test-review", Host: opts.Host}
	if err := execute(ctx, plan, store, &r, opts, call); !errors.Is(err, transient) {
		t.Fatalf("first run: %v", err)
	}
	if err := os.WriteFile(file, []byte("later\n"), 0644); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, root, "add", "nested/word")
	workflowGit(t, root, "commit", "-qm", "later")
	if err := execute(ctx, plan, store, &r, opts, call); err != nil {
		t.Fatal(err)
	}
	if firstCalls.Load() != 1 || secondCalls.Load() != 2 || !slices.Equal(r.Checks, []string{check}) || r.Patch != "" {
		t.Fatalf("review calls = %d, %d, checks = %v, patch = %q", firstCalls.Load(), secondCalls.Load(), r.Checks, r.Patch)
	}
}

func TestStandaloneReviewCompletesWithFindings(t *testing.T) {
	store, opts := workflowFixture(t)
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "review", Task: "audit the fixture"})
	run := record.Run{ID: "audit", Host: opts.Host}
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		if !req.ReadOnly {
			t.Error("audit opened a writable host")
		}
		_, err := io.WriteString(out, `{"findings":["the fixture is missing"]}`)
		return err
	}
	if err := execute(t.Context(), plan, store, &run, opts, call); err != nil {
		t.Fatal(err)
	}
	if run.Status != "completed" || !slices.Equal(run.Findings, []string{"the fixture is missing"}) {
		t.Fatalf("audit receipt: status %q, findings %v", run.Status, run.Findings)
	}
}

func TestResumePreservesReadOnlyAfterSetupFailure(t *testing.T) {
	store, opts := workflowFixture(t)
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "inspect the project"})
	r := record.Run{ID: "read-only-setup", Host: opts.Host}
	sessions := filepath.Join(store.Dir, r.ID, "sessions")
	if err := os.Mkdir(filepath.Dir(sessions), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessions, nil, 0600); err != nil {
		t.Fatal(err)
	}
	opts.ReadOnly = true
	calls := 0
	call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
		calls++
		if !req.ReadOnly {
			return errors.New("resumed builder can write")
		}
		_, err := io.WriteString(out, "inspection finished")
		return err
	}
	if err := execute(t.Context(), plan, store, &r, opts, call); err == nil || calls != 0 {
		t.Fatalf("expected early setup failure, got %v after %d calls", err, calls)
	}
	if err := os.Remove(sessions); err != nil {
		t.Fatal(err)
	}
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	r, err = state.Find(r.ID)
	if err != nil || r.Status != "stopped" {
		t.Fatalf("stopped receipt: %+v, %v", r, err)
	}
	opts.ReadOnly = false
	if err := execute(t.Context(), plan, store, &r, opts, call); err != nil || calls != 1 || r.Patch != "" {
		t.Fatalf("resume: %v, calls %d, patch %q", err, calls, r.Patch)
	}
}

func TestFailedFinalizationRetainsStoppedReceipt(t *testing.T) {
	store, opts := workflowFixture(t)
	if err := os.WriteFile(filepath.Join(store.Dir, "artifacts"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := record.Run{ID: "finalize-failure", Host: opts.Host}
	plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "inspect files"})
	opts.ReadOnly = true
	call := func(_ context.Context, _ host.Request, out, _ io.Writer) error {
		_, err := io.WriteString(out, strings.Repeat("x", 2048))
		return err
	}
	if err := execute(t.Context(), plan, store, &r, opts, call); err == nil {
		t.Fatal("completion should fail on the artifact path")
	}
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := state.Find(r.ID)
	if err != nil || r.Status != "stopped" || saved.Status != "stopped" || saved.Error == "" {
		t.Fatalf("local status %q, saved %+v, error %v", r.Status, saved, err)
	}
}

func TestSkippedRepairWavesDoNotWriteCheckpoints(t *testing.T) {
	x := execution{writes: true, run: &record.Run{}}
	dir := t.TempDir()
	checkpoint := filepath.Join(dir, "checkpoint.json")
	for _, phase := range []string{"fix", "re-review", "integration-review"} {
		batch := []core.Assignment{{Node: core.Node{ID: "conditional", Phase: phase}}}
		if err := x.wave(t.Context(), batch, checkpoint); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 || x.run.Calls != 0 {
		t.Fatalf("skipped waves wrote state: %v, %v", files, err)
	}
}

// isolateEnvironment keeps tests away from the real home, global Git
// configuration and ax state.
func isolateEnvironment(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	t.Setenv("AX_STATE_DIR", filepath.Join(home, "state"))
	t.Setenv("AX_CACHE_DIR", filepath.Join(home, "cache"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

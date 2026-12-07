package workflow

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/core"
	"agenttricks/internal/filelock"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

type Options struct {
	Dir, Host                string
	ReadOnly, AcceptFindings bool
	Out, Log                 io.Writer
	RoleEnabled              func(string) bool
	ResearchBroker           *research.Broker
}
type invoke func(context.Context, host.Request, io.Writer, io.Writer) error

func Execute(ctx context.Context, p core.Plan, store record.Store, r *record.Run, o Options) error {
	if err := ValidateChecks(p.Checks); err != nil {
		return err
	}
	if err := checkGitEnv(); err != nil {
		return err
	}
	return execute(ctx, p, store, r, o, host.Run)
}

// LockPath is the lock a run's ax process holds for as long as it executes.
func LockPath(store record.Store, id string) string { return activity.RunLock(store.Dir, id) }

// Live reports whether another process is executing the run now, by its lock.
func Live(store record.Store, id string) (bool, error) { return filelock.Held(LockPath(store, id)) }

// lockWait allows a concurrent liveness probe time to release the run lock.
const lockWait = time.Second

func lockRun(ctx context.Context, store record.Store, id string) (*os.File, error) {
	wait, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	lock, err := filelock.AcquireContext(wait, LockPath(store, id))
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, fmt.Errorf("lock run %s: it is running in another process: %w", id, filelock.ErrHeld)
	}
	return lock, err
}

func writable(role string) bool { return role == "builder" || role == "fixer" || role == "integrator" }

type modelRoute struct{ route, model string }

type execution struct {
	plan             core.Plan
	opts             Options
	run              *record.Run
	call             invoke
	cp               checkpoint
	pins             map[modelRoute]string
	children         map[string][]string
	repairs          map[string]bool
	work, path       string
	privateState     string
	researchRefs     []int
	group            *groupResearch
	writes, canWrite bool
	findings         []string
	priorFindings    int // unresolved findings that predate the latest candidate patch
	checks           *checkResult
}

type checkResult struct {
	passed   []string
	evidence string
	err      error
}

func execute(ctx context.Context, p core.Plan, store record.Store, r *record.Run, o Options, call invoke) (result error) {
	if p.Root.Model.Route == "current-session" {
		return errors.New("a standalone run needs a fresh root binding; use expand in an open session")
	}
	path := filepath.Join(store.Dir, r.ID)
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	lock, err := lockRun(ctx, store, r.ID)
	if err != nil {
		return err
	}
	defer lock.Close()
	privateState, err := privateStatePath(ctx, o.Dir, store.Dir)
	if err != nil {
		return err
	}
	info, err := availableHost(o.Host)
	if err != nil {
		return err
	}

	x := execution{plan: p, opts: o, run: r, call: call, path: path, work: o.Dir, privateState: privateState, canWrite: info.WorkspaceWrite,
		pins: make(map[modelRoute]string), cp: checkpoint{ReadOnly: o.ReadOnly}}
	file := filepath.Join(path, "checkpoint.json")
	if err := x.restoreCheckpoint(file); err != nil {
		return err
	}
	if err := startRun(ctx, store, r); err != nil {
		return err
	}
	start := time.Now()
	r.Calls = max(r.Calls, x.cp.Calls)
	nodes := append([]core.Assignment{p.Root}, p.Nodes...)
	x.indexNodes(nodes)
	defer func() { result = x.settle(ctx, store, file, nodes, start, result) }()

	if err := x.loadSessions(); err != nil {
		return err
	}
	workers, err := x.prepareResearch(store, file)
	if err != nil {
		return err
	}
	x.writes = !x.opts.ReadOnly && slices.ContainsFunc(nodes, func(a core.Assignment) bool { return writable(a.Role) })
	defer x.removeCandidate()
	if err := x.prepareWorkspace(ctx, file); err != nil {
		return err
	}
	if len(workers) > 0 {
		if err := x.researchGroup(ctx, store, workers, file); err != nil {
			return err
		}
	} else if err := x.runWaves(ctx, nodes, file); err != nil {
		return err
	}
	return x.conclude(ctx, store, nodes)
}

func availableHost(name string) (host.Status, error) {
	info, err := host.Probe(name)
	if err == nil && !info.Available {
		err = fmt.Errorf("%s is unavailable; use ax expand", name)
	}
	return info, err
}

// removeCandidate deletes the candidate clone, once it exists.
func (x *execution) removeCandidate() {
	if x.writes && x.work != x.opts.Dir {
		os.RemoveAll(x.work)
	}
}

// restoreCheckpoint loads the saved checkpoint, or writes the first one.
func (x *execution) restoreCheckpoint(file string) error {
	data, err := os.ReadFile(file)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &x.cp); err != nil {
			return err
		}
		x.opts.ReadOnly = x.cp.ReadOnly
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return err
	case x.run.Status != "":
		return errors.New("saved run has no checkpoint to restore its permissions and progress; start a new run")
	}
	return saveCheckpoint(file, x.cp)
}

func (x *execution) indexNodes(nodes []core.Assignment) {
	x.children = make(map[string][]string)
	x.repairs = make(map[string]bool)
	if x.plan.Root.Phase == "direct-fix" {
		x.repairs[x.plan.Root.ID] = true
	}
	for _, child := range x.plan.Nodes {
		if child.Phase == "fix" || child.Phase == "direct-fix" {
			x.repairs[child.ID] = true
		}
		if child.RequiresBrief() {
			x.children[child.Owner] = append(x.children[child.Owner], child.ID)
		}
	}
}

// settle records how the run ended: completed with its artifacts, or stopped
// with the error, saved even when ctx is already cancelled.
func (x *execution) settle(ctx context.Context, store record.Store, file string, nodes []core.Assignment, start time.Time, result error) error {
	r := x.run
	r.Duration += time.Since(start)
	r.Findings = slices.Clone(x.findings)
	artifacts := x.receipts(nodes, result == nil)
	r.Progress = x.progress(nodes, time.Now())
	if result == nil {
		r.Status = "completed"
		if result = store.Finish(ctx, *r, artifacts); result == nil {
			if err := os.Remove(file); !errors.Is(err, os.ErrNotExist) {
				result = err
			}
			result = errors.Join(result, os.RemoveAll(filepath.Join(x.path, "sessions")))
			if x.cp.ReviewInput != "" && x.work != x.opts.Dir {
				result = errors.Join(result, os.RemoveAll(x.work))
			}
			return result
		}
	}
	r.Status, r.Error = "stopped", result.Error()
	saveCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		saveCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
		defer cancel()
	}
	return errors.Join(result, store.Save(saveCtx, *r))
}

// prepareWorkspace pins the input: a read-only review input, or an isolated
// clone that edits and checks run in.
func (x *execution) prepareWorkspace(ctx context.Context, file string) error {
	if x.cp.ReviewInput != "" && x.privateState != "" && x.cp.PrivateState != x.privateState {
		return errors.New("saved review input predates private state exclusion; start a new run")
	}
	x.cp.PrivateState = x.privateState
	if x.cp.ReviewInput == "" {
		if prefix, e := git(ctx, x.opts.Dir, nil, "rev-parse", "--show-prefix"); e == nil {
			x.cp.Subdir = filepath.FromSlash(strings.TrimSuffix(string(prefix), "\n"))
		}
	}
	if !x.writes {
		if err := x.reviewInput(ctx); err != nil {
			return err
		}
	} else if err := x.cloneCandidate(ctx); err != nil {
		return err
	}
	return saveCheckpoint(file, x.cp)
}

func (x *execution) cloneCandidate(ctx context.Context) error {
	work, err := os.MkdirTemp(x.path, "candidate-*")
	if err != nil {
		return err
	}
	x.work = work // execute removes it when the run ends
	base, err := clone(ctx, x.opts.Dir, work, false, x.privateState)
	if err != nil {
		return fmt.Errorf("isolating candidate for edits or checks: %w", err)
	}
	if x.cp.Base != "" && base != x.cp.Base {
		return errors.New("project HEAD differs from the pinned run base")
	}
	x.cp.Base, x.run.Base = base, base
	return nil
}

func (x *execution) runWaves(ctx context.Context, nodes []core.Assignment, file string) error {
	nodes = slices.Clone(nodes)
	slices.SortStableFunc(nodes, func(a, b core.Assignment) int { return cmp.Compare(a.Wave, b.Wave) }) // Older plans stored parallel leads in lead order.
	for i := 0; i < len(nodes); {
		end := i + 1
		for end < len(nodes) && nodes[end].Wave == nodes[i].Wave {
			end++
		}
		if err := x.wave(ctx, nodes[i:end], file); err != nil {
			return err
		}
		i = end
	}
	return nil
}

// conclude runs the acceptance checks, reports findings and research notes,
// and writes the patch.
func (x *execution) conclude(ctx context.Context, store record.Store, nodes []core.Assignment) error {
	o, r := x.opts, x.run
	if len(x.plan.Checks) > 0 {
		check := x.verify(ctx)
		r.Checks = check.passed
		if check.err != nil {
			return check.err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(x.findings) > 0 {
		if x.writes {
			return fmt.Errorf("unresolved findings: %s", strings.Join(x.findings, "\n"))
		}
		fmt.Fprintln(o.Out, "Review findings")
		fmt.Fprintln(o.Out, printable(strings.Join(x.findings, "\n")))
	}
	if x.plan.ResearchID != "" && isResearchWorkflow(x.plan.Workflow) {
		brief, err := x.saveResearch(ctx, store, nodes)
		if err != nil {
			return err
		}
		if x.group != nil {
			x.printResearchNotes(brief)
		}
	}
	if !x.writes {
		return nil
	}
	patch, err := diff(ctx, x.work, r.Base)
	if err != nil || len(patch) == 0 {
		return err
	}
	r.Patch = filepath.Join(x.path, "candidate.patch")
	if err := os.WriteFile(r.Patch, patch, 0600); err != nil {
		return err
	}
	fmt.Fprintln(o.Out, "Patch", r.Patch)
	return nil
}

func (x *execution) printResearchNotes(brief research.Brief) {
	out := x.opts.Out
	s := x.cp.Sessions[x.plan.Root.ID]
	if s.Clarification != "" {
		fmt.Fprintln(out, printable(s.Clarification))
		return
	}
	for _, note := range s.Notes {
		fmt.Fprint(out, printable(note.Text))
		for _, id := range note.Cites {
			if id > 0 && id <= len(brief.Sources) && research.WebURL(brief.Sources[id-1].URL) {
				fmt.Fprintf(out, " [S%d](<%s>)", id, brief.Sources[id-1].URL)
			}
		}
		fmt.Fprintln(out)
	}
}

func (x *execution) verify(ctx context.Context) *checkResult {
	if x.checks == nil {
		passed, evidence, err := checkCandidate(ctx, x.work, x.path, x.cp.Subdir, x.plan.Checks, x.opts.Log)
		x.checks = &checkResult{passed, evidence, err}
	}
	return x.checks
}

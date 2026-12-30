package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"agenttricks/internal/core"
)

func (x *execution) skip(a core.Assignment) bool {
	switch a.Phase {
	case "fix":
		return !x.writes || len(x.findings) == 0
	case "integration-review", "re-review":
		return len(x.cp.Sessions[reviewSource(a)].Patch) == 0
	}
	return false
}

func reviewSource(a core.Assignment) string {
	if a.After != "" {
		return a.After
	}
	id, _, _ := strings.Cut(a.Condition, " ")
	return id
}

func (x *execution) wave(ctx context.Context, batch []core.Assignment, file string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	batch, err := x.acceptSaved(ctx, batch, file)
	if err != nil || len(batch) == 0 {
		return err
	}
	results := make([]session, len(batch))
	errs := make([]error, len(batch))
	fresh, evidence, err := x.chooseFresh(ctx, batch, results)
	if err != nil {
		return err
	}
	if len(fresh) > 0 {
		if err := x.startWave(ctx, batch, fresh); err != nil {
			return err
		}
		x.runFresh(ctx, batch, fresh, results, errs, evidence)
		for _, i := range fresh {
			if errs[i] != nil && ctx.Err() == nil {
				x.failStep(batch[i].ID)
			}
		}
	}
	x.cp.Calls = x.run.Calls
	for i, s := range results {
		if errs[i] == nil {
			if saved, ok := x.cp.Sessions[s.ID]; !ok || saved.Skipped != s.Skipped {
				if err := x.saveSession(s); err != nil {
					return err
				}
			}
		}
	}
	if err := saveCheckpoint(file, x.cp); err != nil {
		return err
	}
	for i, s := range results {
		if errs[i] != nil {
			return errs[i]
		}
		if err := x.accept(ctx, batch[i], s); err != nil {
			return x.invalidate(batch[i:], file, err)
		}
	}
	return nil
}

// acceptSaved replays the saved leading sessions of batch and returns the
// assignments still to run.
func (x *execution) acceptSaved(ctx context.Context, batch []core.Assignment, file string) ([]core.Assignment, error) {
	i := 0
	for ; i < len(batch); i++ {
		a := batch[i]
		s, ok := x.cp.Sessions[a.ID]
		skip := x.skip(a)
		if !ok && skip {
			if x.cp.Sessions == nil {
				x.cp.Sessions = make(map[string]session)
			}
			x.cp.Sessions[a.ID] = session{ID: a.ID, Skipped: true}
			continue
		}
		if !ok || s.Skipped != skip {
			break
		}
		if err := x.accept(ctx, a, s); err != nil {
			return nil, x.invalidate(batch[i:], file, err)
		}
	}
	return batch[i:], nil
}

// chooseFresh fills results for skipped and already saved assignments and
// returns the indexes that need a model call, with the check evidence reviewers get.
func (x *execution) chooseFresh(ctx context.Context, batch []core.Assignment, results []session) (fresh []int, evidence string, err error) {
	for i, a := range batch {
		if x.skip(a) {
			results[i] = session{ID: a.ID, Skipped: true}
			continue
		}
		if a.Phase == "integrate" && x.writes && len(x.findings) > 0 {
			return nil, "", errors.New("unresolved review findings block integration: " + strings.Join(x.findings, "\n"))
		}
		if a.Phase == "fix" && !x.opts.AcceptFindings {
			return nil, "", fmt.Errorf("review requires a decision: %s\nresume with ax resume %s --accept-findings", strings.Join(x.findings, "\n"), x.run.ID)
		}
		if prev, ok := x.cp.Sessions[a.ID]; ok && !prev.Skipped {
			results[i] = prev
			continue
		}
		if a.Role == "reviewer" && len(x.plan.Checks) > 0 {
			check := x.verify(ctx)
			if check.err != nil && (check.evidence == "" || ctx.Err() != nil) {
				return nil, "", check.err
			}
			evidence = check.evidence
		}
		if err := x.roleAllowed(a.Role); err != nil {
			return nil, "", err
		}
		fresh = append(fresh, i)
	}
	return fresh, evidence, nil
}

func (x *execution) runFresh(ctx context.Context, batch []core.Assignment, fresh []int, results []session, errs []error, evidence string) {
	var wg sync.WaitGroup
	for _, i := range fresh {
		a := batch[i]
		if pin := x.pins[modelRoute{a.Model.Route, a.Model.ID}]; pin != "" {
			a.Model.ID = pin
		}
		fmt.Fprintln(x.opts.Log, "start", a.ID, a.Model.ID)
		wg.Go(func() {
			results[i], errs[i] = x.assignment(ctx, a, x.cp.Sessions[a.Owner].Assignments[a.ID], strings.Join(x.findings, "\n"), evidence)
			results[i].SentModel = a.Model.ID
		})
	}
	wg.Wait()
	for _, i := range fresh {
		if results[i].Started {
			x.run.Calls++
		}
	}
}

func (x *execution) accept(ctx context.Context, a core.Assignment, s session) error {
	if s.Skipped {
		return nil
	}
	if a.Role == "reviewer" {
		finding, err := reviewFindings(a.ID, s.Reply)
		if err != nil {
			return err
		}
		s.Finding = finding
	}
	if len(s.Patch) > 0 {
		if err := combine(ctx, x.work, s.Patch, s.ID); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		x.priorFindings = len(x.findings)
		x.checks = nil
	}
	if s.Usage.ModelID != "" {
		x.pins[modelRoute{a.Model.Route, a.Model.ID}] = s.Usage.ModelID
	}
	if a.Phase == "re-review" && x.repairs[reviewSource(a)] {
		x.findings = x.findings[x.priorFindings:]
		x.priorFindings = 0
	}
	if s.Finding != "" {
		x.findings = append(x.findings, s.Finding)
	}
	if len(x.plan.Nodes) == 0 || a.Role == "reviewer" || a.Role == "integrator" || reportsUnresolved(a.Role) || !x.writes {
		fmt.Fprintln(x.opts.Out, printable(s.Reply))
	}
	fmt.Fprintln(x.opts.Log, "done ", a.ID)
	return nil
}

func (x *execution) roleAllowed(role string) error {
	if x.opts.RoleEnabled != nil && !x.opts.RoleEnabled(role) {
		return fmt.Errorf("role %s is disabled in the current settings", role)
	}
	return nil
}

// reportsUnresolved is true for roles whose reply may name work they could not
// finish; hiding it would leave the user believing the task is complete.
func reportsUnresolved(role string) bool { return role == "builder" || role == "fixer" }

// printable drops terminal control characters from model text, keeping line
// breaks and tabs, so a reply cannot inject escape or OSC sequences.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, text)
}

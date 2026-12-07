package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Warning codes, so callers and tests never repeat the strings.
const (
	WarnNotGit          = "not_git"
	WarnHostModel       = "host_model"
	WarnHostEffort      = "host_effort"
	WarnParallel        = "parallel"
	WarnUsageLimit      = "usage_limit"
	currentSessionRoute = "current-session"
)

// LimitWindow is what local data says about the account's current limit window.
// CapacityUSD is the API-price value of a full window, 0 when unknown.
type LimitWindow struct {
	Label       string
	Used        float64 // fraction used, 0..1
	Resets      time.Time
	CapacityUSD float64
	ExhaustsAt  time.Time // supported projection within the planned run
}

// Facts is what the command layer knows about the machine and the harness.
// The core package reads no files, so tests pass facts directly.
type Facts struct {
	Git                                            bool
	Host                                           string
	HostKnown, HostSelectsModel, HostSelectsEffort bool
	Limit                                          *LimitWindow
	Now                                            time.Time
}

// Preflight lists, with fixes, whatever would stop the plan before it runs.
// It is deterministic and reads nothing.
func Preflight(p Plan, f Facts, est Estimates) []Warning {
	var out []Warning
	if !f.Git && writesFiles(p) {
		out = append(out, Warning{WarnNotGit,
			"this directory is not a git repository, so writers cannot be isolated and their patches cannot be kept apart",
			"git init, or run ax from the project's repository (--project DIR)"})
	}
	out = append(out, hostFindings(p, f)...)
	if need := RequiredParallel(p); need > p.MaxParallel {
		out = append(out, Warning{WarnParallel,
			fmt.Sprintf("the plan can need %d live sessions at once and max_parallel is %d", need, p.MaxParallel),
			fmt.Sprintf("--max-parallel %d", need)})
	}
	if lim := limitWarning(p, f, est); lim != nil {
		out = append(out, *lim)
	}
	return out
}

func writesFiles(p Plan) bool {
	for _, a := range append([]Assignment{p.Root}, p.Nodes...) {
		switch a.Role {
		case "builder", "fixer", "integrator":
			return true
		}
	}
	return false
}

func hostFindings(p Plan, f Facts) []Warning {
	if !f.HostKnown {
		return nil
	}
	var models, efforts bool
	for _, a := range append([]Assignment{p.Root}, p.Nodes...) {
		if a.Model.Route == currentSessionRoute {
			continue
		}
		models = models || a.Model.ID != ""
		efforts = efforts || a.Model.Effort != ""
	}
	var out []Warning
	if models && !f.HostSelectsModel {
		out = append(out, Warning{WarnHostModel,
			fmt.Sprintf("%s cannot select a model for a session, so every session uses the model you chose inside %s", f.Host, f.Host),
			fmt.Sprintf("choose the model in %s before the run, or use a harness that selects models (ax help hosts)", f.Host)})
	}
	if efforts && !f.HostSelectsEffort {
		out = append(out, Warning{WarnHostEffort,
			fmt.Sprintf("%s cannot select a reasoning effort for a session, so the planned efforts are not applied", f.Host),
			fmt.Sprintf("set the effort inside %s, or use a harness that selects effort (ax help hosts)", f.Host)})
	}
	return out
}

// fitOwnerLifetimes splits a planned wave when owners from earlier waves are
// still waiting for descendants. A live owner consumes a slot until its last child finishes.
func fitOwnerLifetimes(t *Topology, limit int) {
	last := make(map[string]int)
	for i := len(t.Nodes) - 1; i > 0; i-- {
		n := t.Nodes[i]
		last[n.Owner] = max(last[n.Owner], i, last[n.ID])
	}
	var live []int
	wave, previous := 0, -1
	for i := 1; i < len(t.Nodes); i++ {
		n := &t.Nodes[i]
		if n.Wave != previous || 2+len(live) > limit {
			wave++
			previous = n.Wave
			live = slices.DeleteFunc(live, func(end int) bool { return end < i })
		}
		live = append(live, max(i, last[n.ID]))
		n.Wave = wave
	}
	t.Waves = wave
}

// RequiredParallel is the smallest --max-parallel under which every owner
// stays live while its descendants run: the peak of live sessions, root
// included.
func RequiredParallel(p Plan) int {
	if len(p.Nodes) == 0 {
		return 1
	}
	endWaves := make(map[string]int)
	deltas := make([]int, p.Waves+2)
	for i := len(p.Nodes) - 1; i >= 0; i-- {
		a := p.Nodes[i]
		end := max(a.Wave, endWaves[a.ID])
		endWaves[a.Owner] = max(endWaves[a.Owner], end)
		deltas[a.Wave]++
		deltas[end+1]--
	}
	live, peak := 1, 1
	for _, d := range deltas {
		live += d
		peak = max(peak, live)
	}
	return peak
}

// limitFinding compares the plan's estimated API-price value with what is left
// in the current limit window. No window or no capacity means no finding.
func limitWarning(p Plan, f Facts, est Estimates) *Warning {
	lim := f.Limit
	if lim == nil {
		return nil
	}
	if !lim.ExhaustsAt.IsZero() {
		return &Warning{WarnUsageLimit,
			fmt.Sprintf("at the observed rate, the %s window may run out in %s during this estimated %s run", lim.Label, roundDuration(lim.ExhaustsAt.Sub(f.Now)), roundDuration(time.Duration(est.Seconds)*time.Second)),
			fmt.Sprintf("check ax usage plans --offline, or start after %s", lim.Resets.Local().Format("Mon 15:04"))}
	}
	if lim.CapacityUSD <= 0 {
		return nearlyUsed(lim, f.Now)
	}
	if est.CostUSD == nil {
		return nil
	}
	left := (1 - lim.Used) * lim.CapacityUSD
	if *est.CostUSD <= left {
		return nil
	}
	fit := fitAgents(p, est, left)
	reset := ""
	fix := "start after the reset"
	if !lim.Resets.IsZero() {
		reset = fmt.Sprintf("; it resets in %s", roundDuration(lim.Resets.Sub(f.Now)))
		fix = fmt.Sprintf("start after %s", lim.Resets.Local().Format("15:04"))
	}
	fixes := []string{fix}
	if fit > 0 && fit < p.Delegated {
		fixes = append(fixes, fmt.Sprintf("--agents %d fits", fit))
	}
	fixes = append(fixes, "a lower --effort")
	return &Warning{WarnUsageLimit,
		fmt.Sprintf("the plan is estimated at about $%.2f of API-price use and the %s limit window has about $%.2f left (%.0f%% used)%s",
			*est.CostUSD, lim.Label, left, lim.Used*100, reset),
		strings.Join(fixes, ", or ")}
}

// fitAgents is how many delegated sessions fit in budget, scaling the delegated
// share of the estimate evenly; 0 when not even the root fits.
func fitAgents(p Plan, est Estimates, budget float64) int {
	if p.Delegated == 0 || est.CostUSD == nil || len(est.Assignments) == 0 || est.Assignments[0].CostUSD == nil {
		return 0
	}
	rest := *est.CostUSD - *est.Assignments[0].CostUSD
	if rest <= 0 {
		return 0
	}
	room := budget - *est.Assignments[0].CostUSD
	if room <= 0 {
		return 0
	}
	return int(room / (rest / float64(len(est.Assignments)-1)))
}

func roundDuration(d time.Duration) time.Duration {
	if d < time.Minute {
		return d.Round(time.Second)
	}
	return d.Round(time.Minute)
}

// nearlyUsedFraction is where a window of unknown size counts as spent: its
// remainder is too small for any plan to count on.
const nearlyUsedFraction = 0.9

// nearlyUsed warns about a window whose size is unknown but which is almost
// spent, so a plan started now would stop early.
func nearlyUsed(lim *LimitWindow, now time.Time) *Warning {
	if lim.Used < nearlyUsedFraction {
		return nil
	}
	fix := "start after the window resets"
	reset := ""
	if !lim.Resets.IsZero() {
		reset = fmt.Sprintf("; it resets in %s", roundDuration(lim.Resets.Sub(now)))
		fix = fmt.Sprintf("start after %s", lim.Resets.Local().Format("15:04"))
	}
	return &Warning{WarnUsageLimit,
		fmt.Sprintf("the %s limit window is %.0f%% used, so the plan is likely to stop early%s", lim.Label, lim.Used*100, reset), fix}
}

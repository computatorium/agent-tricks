package tips

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/settings"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const (
	// waitingAfter is how long a session waits before it is worth a tip.
	waitingAfter = time.Minute
	nearlyFull   = 0.9
	// daysPerWeek turns a daily mean into a week.
	daysPerWeek = 7
)

// The dash.screen IDs the tips point at.
const (
	screenPlans  = "plans"
	screenAgents = "agents"
)

// rule is one tip: its catalog entry and the condition that produces it.
type rule struct {
	Entry
	check func(Facts) (Tip, bool)
}

// rules is the one table of tips; the order is the catalog order. Each When
// is built from the thresholds the check uses, so the two cannot disagree.
func rules() []rule {
	return []rule{
		{Entry{LimitSoon, LevelWarn, fmt.Sprintf("a limit window is on course to run out before it resets, or is %s used", report.Percent(nearlyFull))}, limitSoon},
		{Entry{BudgetPace, LevelWarn, "a budget is at its warning level or over, or its forecast is over the limit"}, budgetPace},
		{Entry{SessionWaiting, LevelWarn, fmt.Sprintf("a live session has waited for you longer than %s, and its log shows no request since", report.Span(waitingAfter))}, sessionWaiting},
		{Entry{RunUnfinished, LevelAct, "an ax run is unfinished, no process or lead works on it now, and a command continues it"}, runUnfinished},
		{Entry{BudgetUnset, LevelInfo, fmt.Sprintf("no budget is set and a week of spending at the recent rate is %s or more", report.Money(budgetFloor))}, budgetUnset},
		{Entry{TierFit, LevelInfo, fmt.Sprintf("a cheaper plan tier would hold the busiest week within %s of its allowance, measured over %d weeks or more",
			report.Percent(fitNeed), fitMeasuredWeeks)}, tierFit},
		{Entry{HooksOff, LevelInfo, fmt.Sprintf("a harness that has hooks logged a request in the last %s, but its ax hooks are not installed", report.Span(activeWithin))}, hooksOff},
		{Entry{HarnessUnread, LevelInfo, "an installed harness whose log format ax reads has log files but no requests in them"}, harnessUnread},
		{Entry{AccountsOff, LevelInfo, "account queries are off while subscription plans exist"}, accountsOff},
		{Entry{PricesStale, LevelInfo, "usage was priced from a table older than models.stale_after"}, pricesStale},
		{Entry{FactsStale, LevelInfo, "a visible plan uses facts older than usage.stale_after"}, factsStale},
	}
}

func catalog() []Entry {
	table := rules()
	entries := make([]Entry, len(table))
	for i := range table {
		entries[i] = table[i].Entry
	}
	return entries
}

func evaluate(f Facts, limit int) []Tip {
	hidden := hiddenIDs(f)
	var out []Tip
	for _, r := range rules() {
		if hidden[r.ID] {
			continue
		}
		if tip, ok := r.check(f); ok {
			tip.ID, tip.Level = r.ID, r.Level
			out = append(out, tip)
		}
	}
	levels := Levels()
	slices.SortStableFunc(out, func(a, b Tip) int {
		return cmp.Compare(slices.Index(levels, a.Level), slices.Index(levels, b.Level))
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// option reads a setting, falling back to the registry default when the
// caller supplies no lookup.
func option(f Facts, name string) string {
	if f.Option != nil {
		return f.Option(name)
	}
	spec, _ := settings.Lookup(name)
	return spec.Default
}

func hiddenIDs(f Facts) map[ID]bool {
	hidden := map[ID]bool{}
	for _, word := range strings.Split(option(f, "usage.tips.hidden"), ",") {
		if word = strings.TrimSpace(word); word != "" {
			hidden[ID(word)] = true
		}
	}
	return hidden
}

func clock(f Facts) time.Time {
	if !f.Work.At.IsZero() {
		return f.Work.At
	}
	return f.Snapshot.Now
}

func limitSoon(f Facts) (Tip, bool) {
	var best string
	var bestScore float64
	for _, p := range f.Snapshot.Plans {
		for _, w := range p.Windows {
			text, score, ok := windowTrouble(p, w, f.Snapshot.Now)
			if ok && (best == "" || score > bestScore) {
				best, bestScore = text, score
			}
		}
	}
	return Tip{Text: best, Do: "ax usage plans", Screen: screenPlans}, best != ""
}

// windowTrouble describes a window that will not last, and when it resets;
// the score ranks windows by how soon the limit bites, a run-out above any
// plain high use.
func windowTrouble(p usage.Plan, w usage.Window, at time.Time) (text string, score float64, ok bool) {
	name := p.Name + " " + w.Label
	resets := ""
	if w.Resets.After(at) {
		resets = Sep + "resets in " + report.Span(w.Resets.Sub(at))
	}
	if w.HasPace && w.Pace >= 1 && !w.RunsOut.IsZero() {
		wait := max(w.RunsOut.Sub(at), 0)
		return fmt.Sprintf("%s runs out in %s%s", name, report.Span(wait), resets), 2 - wait.Hours()/(24*daysPerWeek), true
	}
	if w.Used >= nearlyFull {
		return fmt.Sprintf("%s is %s used%s", name, report.Percent(w.Used), resets), w.Used, true
	}
	return "", 0, false
}

func budgetPace(f Facts) (Tip, bool) {
	var text string
	var rank int
	for _, b := range f.Snapshot.Budgets {
		kind, found := 0, ""
		switch {
		case b.Level == usage.BudgetExceeded:
			kind, found = 3, fmt.Sprintf("%s budget passed: %s of %s", b.Period, report.Money(b.Spent), report.Money(b.Limit))
		case b.Level == usage.BudgetWarn:
			kind, found = 2, fmt.Sprintf("%s budget at %s of %s", b.Period, report.Money(b.Spent), report.Money(b.Limit))
		case b.Limit > 0 && b.Forecast > b.Limit:
			kind, found = 1, fmt.Sprintf("%s budget on course for %s of %s", b.Period, report.Money(b.Forecast), report.Money(b.Limit))
		}
		if kind > rank {
			text, rank = found, kind
		}
	}
	return Tip{Text: text, Do: "ax usage", Screen: screenPlans}, rank > 0
}

// sessionWaiting reads the merged session rows, not the hooks alone: a
// session whose log shows a request after it began to wait was answered.
func sessionWaiting(f Facts) (Tip, bool) {
	at := clock(f)
	var longest time.Duration
	count := 0
	var first report.WorkRow
	for _, row := range report.WorkRows(f.Snapshot, f.Work, at) {
		if row.State != activity.LiveWaiting {
			continue
		}
		if wait := at.Sub(row.Since); wait > waitingAfter {
			if count == 0 || wait > longest {
				longest, first = wait, row
			}
			count++
		}
	}
	text := fmt.Sprintf("%s has waited for you for %s", report.HarnessName(f.Snapshot, first.Harness), report.Span(longest))
	if count > 1 {
		text = fmt.Sprintf("%d sessions wait for you, longest %s", count, report.Span(longest))
	}
	return Tip{Text: text, Do: "ax usage activity", Screen: screenAgents}, count > 0
}

// runUnfinished suggests a continuation for recent runs with a command
// available and nobody working on them.
func runUnfinished(f Facts) (Tip, bool) {
	var newest activity.Run
	count := 0
	for _, r := range f.Work.Unfinished() {
		if r.Next == "" || r.Active {
			continue
		}
		if count == 0 || r.Updated.After(newest.Updated) {
			newest = r
		}
		count++
	}
	summary := "1 unfinished run"
	text := "unfinished run: " + newest.Task
	if count > 1 {
		summary = fmt.Sprintf("%d unfinished runs", count)
		text = fmt.Sprintf("%d runs are unfinished, newest: %s", count, newest.Task)
	}
	return Tip{Text: text, Summary: summary, Detail: newest.Task, Do: newest.Next, Screen: screenAgents}, count > 0
}

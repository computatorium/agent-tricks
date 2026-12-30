package report

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/logs"
)

// recentSession is how long after its last request a session still counts as
// active for the work views.
const recentSession = time.Hour

// WorkRow is one harness session in the work views: what its hooks last
// reported, merged with what its logs show.
type WorkRow struct {
	Harness  string             `json:"harness"`
	Session  string             `json:"session"`
	Provider string             `json:"provider,omitempty"`
	Account  string             `json:"account,omitempty"`
	Project  string             `json:"project,omitempty"`
	Model    string             `json:"model,omitempty"`
	State    activity.LiveState `json:"state,omitempty"` // empty when no hook has reported this session
	Since    time.Time          `json:"since,omitzero"`  // when it entered State
	Seen     time.Time          `json:"seen,omitzero"`   // the newest hook report
	// Subagents is how many delegated agents finished since the last prompt, by the hooks.
	Subagents        int          `json:"subagents,omitempty"`
	Cost             float64      `json:"cost"`
	Priced           usage.Priced `json:"priced,omitempty"`
	UnpricedRequests int          `json:"unpriced_requests,omitempty"`
	Requests         int          `json:"requests"`
	Last             time.Time    `json:"last,omitzero"` // the newest request
}

func (r WorkRow) CostText(unicode bool) string {
	return costText(r.Priced, r.Cost, r.UnpricedRequests, unicode)
}

// SessionID is the session ID without the directory and extension of the log
// that names it, which is how hooks and logs both identify a session.
func SessionID(id string) string { return strings.TrimSuffix(filepath.Base(id), ".jsonl") }

// ShortID is the first twelve characters of a session ID.
func ShortID(id string) string {
	if runes := []rune(id); len(runes) > 12 {
		return string(runes[:12])
	}
	return id
}

// WorkRows merges the usage sessions active in the last hour with the live
// sessions that reported through hooks, matched by harness and session ID;
// a hook's host is named as its logs name the harness. Sessions known only
// from a hook are included. A session that waits by its hooks but logged a
// request since it began to wait is working: the user answered, and no hook
// said so. Waiting sessions come first, then working, idle and those with no
// hook report; the newest first within each.
func WorkRows(s usage.Snapshot, w activity.Overview, now time.Time) []WorkRow {
	var rows []WorkRow
	index := map[string]int{}
	for _, session := range s.Stats.Sessions {
		if session.Last.IsZero() || now.Sub(session.Last) >= recentSession {
			continue
		}
		id := SessionID(session.ID)
		index[session.Harness+"\x00"+id] = len(rows)
		rows = append(rows, WorkRow{Harness: session.Harness, Session: id, Project: session.Project, Model: session.Model,
			Provider: session.Provider, Account: session.Account, Cost: session.Cost, Priced: session.Priced, UnpricedRequests: session.UnpricedRequests, Requests: session.Requests, Last: session.Last})
	}
	for _, live := range w.Live {
		harness, id := logs.HarnessOf(live.Harness), SessionID(live.Session)
		at, found := index[harness+"\x00"+id]
		if !found {
			at = len(rows)
			rows = append(rows, WorkRow{Harness: harness, Session: id})
		}
		row := &rows[at]
		row.State, row.Since, row.Seen, row.Subagents = live.State, live.Since, live.Seen, live.Subagents
		if row.State == activity.LiveWaiting && row.Last.After(live.Since) {
			row.State = activity.LiveWorking
		}
		row.Project = cmp.Or(row.Project, live.Project)
		row.Model = cmp.Or(row.Model, live.Model)
	}
	slices.SortStableFunc(rows, func(a, b WorkRow) int {
		return cmp.Or(cmp.Compare(stateRank(a.State), stateRank(b.State)), b.newest().Compare(a.newest()))
	})
	return rows
}

// newest is when the session was last heard from, by hook or by log.
func (r WorkRow) newest() time.Time {
	if r.Seen.After(r.Last) {
		return r.Seen
	}
	return r.Last
}

func stateRank(s activity.LiveState) int {
	switch s {
	case activity.LiveWaiting:
		return 0
	case activity.LiveWorking:
		return 1
	case activity.LiveIdle:
		return 2
	}
	return 3
}

// liveTone is the tone of a session state: working is going well, waiting
// needs the user, idle is quiet.
func liveTone(s activity.LiveState) Tone {
	switch s {
	case activity.LiveWorking:
		return ToneGood
	case activity.LiveWaiting:
		return ToneWarn
	}
	return ToneDim
}

// LiveMark is the glyph before a session state: a filled dot for work that is
// going on or waiting on the user, a ring for idle.
func LiveMark(s activity.LiveState, unicode bool) string {
	if s == activity.LiveIdle {
		return glyphs(unicode).Glyph(tui.GlyphRing)
	}
	return glyphs(unicode).Glyph(tui.GlyphDot)
}

func stateCell(r WorkRow, unicode bool) Parts {
	if r.State == "" {
		return P(ToneFaint, Dash(unicode))
	}
	return P(liveTone(r.State), LiveMark(r.State, unicode)+" "+string(r.State))
}

// ProjectName is the last element of a project path, or a stand-in.
func ProjectName(path string) string {
	if path == "" {
		return "(no project)"
	}
	return filepath.Base(path)
}

// SessionTable lays the work rows out as a table.
func SessionTable(rows []WorkRow, now time.Time, unicode bool) Table {
	t := Table{Columns: []Column{{Title: "state"}, {Title: "harness"}, {Title: "project"}, {Title: "model"}, {Title: "session"},
		{Title: "cost", Right: true}, {Title: "for", Right: true}}}
	for _, r := range rows {
		cost, since := P(ToneFaint, Dash(unicode)), P(ToneFaint, Dash(unicode))
		if r.Requests > 0 {
			cost = P(ToneStrong, r.CostText(unicode))
		}
		if !r.Since.IsZero() {
			since = P(ToneDim, Span(now.Sub(r.Since)))
		}
		t.Rows = append(t.Rows, []Parts{stateCell(r, unicode), P(ToneNormal, r.Harness), P(ToneNormal, ProjectName(r.Project)),
			P(ToneNormal, r.Model), P(ToneStrong, ShortID(r.Session)), cost, since})
	}
	return t
}

// runTone is the tone of a run's state: interrupted and stopped runs are
// yellow, as they wait for the user, and old ones are dim, as they wait for
// nobody in particular.
func runTone(r activity.Run) Tone {
	switch {
	case r.State == activity.RunCompleted, r.Old:
		return ToneDim
	case r.State == activity.RunInterrupted, r.State == activity.RunStopped:
		return ToneWarn
	case r.State == activity.RunRunning:
		return ToneGood
	}
	return ToneNormal
}

// runProject is the folder of a run's project; an empty one is unknown, as
// older ax versions did not record it.
func runProject(r activity.Run) string {
	if r.Project == "" {
		return "(unknown project)"
	}
	return ProjectName(r.Project)
}

const (
	runTaskWidth = 40
	runBarWidth  = 8
)

// RunTable lays ax runs out as a table, old runs dim throughout. With next,
// the command that continues each run is the last column.
func RunTable(runs []activity.Run, now time.Time, unicode, next bool) Table {
	t := Table{Columns: []Column{{Title: "state"}, {Title: "task"}, {Title: "project"}, {Title: "host"}, {Title: "steps"}, {Title: "updated", Right: true}}}
	if next {
		t.Columns = append(t.Columns, Column{Title: "next"})
	}
	for _, r := range runs {
		tone := runTone(r)
		strong, normal, accent := ToneStrong, ToneNormal, ToneAccent
		if r.Old {
			strong, normal, accent = ToneDim, ToneDim, ToneDim
		}
		cells := []Parts{P(tone, string(r.State)), P(strong, tui.Truncate(Clean(r.Task), runTaskWidth, glyphs(unicode).Glyph(tui.GlyphEllipsis))),
			P(normal, Clean(runProject(r))), P(normal, r.Host), stepsCell(r, tone, unicode), P(ToneDim, Span(now.Sub(r.Updated))+" ago")}
		if next {
			cells = append(cells, P(accent, r.Next))
		}
		t.Rows = append(t.Rows, cells)
	}
	return t
}

func stepsCell(r activity.Run, tone Tone, unicode bool) Parts {
	if r.Steps.Total == 0 {
		return P(ToneFaint, Dash(unicode))
	}
	bar := Bar(float64(r.Steps.Done)/float64(r.Steps.Total), runBarWidth, tone, unicode)
	return append(bar, Part{Text: " " + Count(r.Steps.Done) + "/" + Count(r.Steps.Total), Tone: ToneDim})
}

// WorkSummary is the counts of a work overview in one line, such as
// "3 working · 1 waiting (codex agent-tricks 4m) · 2 runs unfinished · awake held".
// It is empty when there is nothing to say.
func WorkSummary(s usage.Snapshot, w activity.Overview, now time.Time, unicode bool) Parts {
	// Counted from the merged rows, so a session whose log moved on since it
	// began to wait counts as working here exactly as it does in the table.
	var working int
	var waiting []WorkRow
	for _, row := range WorkRows(s, w, now) {
		switch row.State {
		case activity.LiveWorking:
			working++
		case activity.LiveWaiting:
			waiting = append(waiting, row)
		}
	}
	var parts []Parts
	if working > 0 {
		parts = append(parts, P(ToneGood, Count(working)+" working"))
	}
	if len(waiting) > 0 {
		text := Count(len(waiting)) + " waiting"
		first := waiting[0]
		detail := first.Harness + " " + ProjectName(first.Project)
		if !first.Since.IsZero() {
			detail += " " + Span(now.Sub(first.Since))
		}
		text += " (" + Clean(detail) + ")"
		parts = append(parts, P(ToneWarn, text))
	}
	if runs := w.Unfinished(); len(runs) > 0 {
		parts = append(parts, P(ToneWarn, Count(len(runs))+" "+Plural(len(runs), "run")+" unfinished"))
	}
	if w.Awake.Held {
		parts = append(parts, P(ToneNormal, "awake held"))
	}
	var out Parts
	for i, part := range parts {
		if i > 0 {
			out = append(out, Part{Text: Dot(unicode), Tone: ToneDim})
		}
		out = append(out, part...)
	}
	return out
}

// WriteTable prints a table the way the breakdown views do.
func WriteTable(p *ui.Printer, t Table) { writeLines(p, tableLines(p, t, 0)) }

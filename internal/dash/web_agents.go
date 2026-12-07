package dash

import (
	"strings"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/awake"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func webAgents(s usage.Snapshot, w activity.Overview) []webGroup {
	now := webGroup{Title: "Now"}
	if !w.Loaded {
		now.Empty = "Reading sessions, runs and keep-awake"
		return []webGroup{now}
	}
	rows := agentRowsOf(s, w)
	var working, waiting int
	for _, row := range rows.sessions {
		switch row.State {
		case activity.LiveWorking:
			working++
		case activity.LiveWaiting:
			waiting++
		}
	}
	unfinished := len(w.Unfinished())
	now.metric("Working", report.Count(working), "good")
	now.metric("Waiting", report.Count(waiting), "warn")
	now.metric("Unfinished runs", report.Count(unfinished), "")
	if s.Stats.Burn > 0 {
		now.metric("Burn rate", report.Money(s.Stats.Burn)+"/h", "")
		now.metric("Active sessions", report.Count(s.Stats.Active), "")
	}
	for _, note := range w.Notes {
		now.note(note, "warn")
	}
	sessions := webGroup{Title: "Sessions", Table: webWorkTable(s, rows)}
	if len(rows.sessions) == 0 {
		sessions.Empty = "No live sessions"
		if len(w.Hooks) == 0 {
			sessions.Empty = "No sessions have reported through hooks"
			sessions.Command = "ax hook on"
		}
	}
	runs := webGroup{Title: "ax runs", Table: webRunTable(s.Now, rows)}
	if len(w.Runs) == 0 {
		runs.Empty, runs.Command = "No ax runs yet", "ax plan TASK"
	}
	return []webGroup{now, sessions, runs, webAwake(s.Now, w.Awake), webResearch(w.Briefs)}
}

func webWorkTable(s usage.Snapshot, rows agentRows) *webTable {
	if len(rows.sessions) == 0 {
		return nil
	}
	table := webDataTable(webColumn{Title: "Session"}, webColumn{Title: "State"}, webColumn{Title: "Harness"},
		webColumn{Title: "Project"}, webColumn{Title: "Model"},
		webColumn{Title: "Cost", Right: true}, webColumn{Title: "Time in state", Right: true})
	for i, row := range rows.sessions {
		cost, since := "", ""
		if row.Requests > 0 {
			cost = report.CostCell(row.Priced, row.Cost, true)
		}
		if !row.Since.IsZero() {
			since = report.Span(s.Now.Sub(row.Since))
		}
		entry := table.addRow(rows.drill(i), report.ShortID(row.Session), string(row.State), report.HarnessName(s, row.Harness),
			report.ProjectName(row.Project), row.Model, cost, since)
		entry.number(5, row.Cost)
		entry.number(6, s.Now.Sub(row.Since).Seconds())
	}
	return table
}

func webRunTable(now time.Time, rows agentRows) *webTable {
	if len(rows.runs) == 0 {
		return nil
	}
	table := webDataTable(webColumn{Title: "Task"}, webColumn{Title: "State"},
		webColumn{Title: "Project"}, webColumn{Title: "Host"}, webColumn{Title: "Steps"},
		webColumn{Title: "Updated", Right: true})
	for i, run := range rows.runs {
		steps := ""
		if run.Steps.Total > 0 {
			steps = report.Count(run.Steps.Done) + " of " + report.Count(run.Steps.Total)
		}
		entry := table.addRow(rows.drill(i+len(rows.sessions)), run.Task, string(run.State),
			report.ProjectName(run.Project), run.Host, steps, webAge(now, run.Updated))
		if run.Steps.Total > 0 {
			entry.number(4, float64(run.Steps.Done)/float64(run.Steps.Total))
		}
		entry.number(5, float64(run.Updated.UnixMilli()))
	}
	return table
}

func webAwake(now time.Time, a awake.State) webGroup {
	g := webGroup{Title: "Keep-awake"}
	if a.Held {
		g.fact("State", "Held")
		g.fact("Targets", strings.Join(namesOf(a.Targets), ", "))
		if !a.Until.IsZero() {
			g.fact("Until", a.Until.Local().Format("15:04"))
		}
	} else {
		g.fact("State", "Off")
		g.Command = "ax awake on"
	}
	g.fact("Paused", a.Paused)
	g.fact("Unavailable targets", strings.Join(namesOf(a.Unsupported), ", "))
	for _, note := range a.Notes {
		g.note(note, "warn")
	}
	if len(a.Owners) > 0 {
		g.Table = webDataTable(webColumn{Title: "Owner"}, webColumn{Title: "Since"})
		for _, owner := range a.Owners {
			entry := g.Table.addRow(drill{}, owner.Name, webAge(now, owner.Since))
			entry.number(1, float64(owner.Since.UnixMilli()))
		}
	}
	return g
}

func webResearch(briefs []activity.Brief) webGroup {
	g := webGroup{Title: "Research"}
	if len(briefs) == 0 {
		g.Empty, g.Command = "No saved research", "ax research QUESTION"
		return g
	}
	g.Table = webDataTable(webColumn{Title: "Project"}, webColumn{Title: "Brief"}, webColumn{Title: "Question"})
	for _, brief := range briefs {
		g.Table.addRow(drill{}, report.ProjectName(brief.Project), brief.ID, brief.Question)
	}
	return g
}

func webAge(now, then time.Time) string {
	if then.IsZero() {
		return ""
	}
	return report.Span(now.Sub(then)) + " ago"
}

func webWorkDetail(s usage.Snapshot, w activity.Overview, target drill) []webGroup {
	harness, id, _ := splitWork(target.value)
	for _, row := range report.WorkRows(s, w, s.Now) {
		if row.Harness == harness && row.Session == id {
			return webWorkGroups(s, row)
		}
	}
	return nil
}

func webWorkGroups(s usage.Snapshot, row report.WorkRow) []webGroup {
	g := webGroup{Title: "Session"}
	g.fact("Harness", report.HarnessName(s, row.Harness))
	g.fact("Session", row.Session)
	g.fact("Project", row.Project)
	g.fact("Model", row.Model)
	g.fact("State", string(row.State))
	if !row.Since.IsZero() {
		g.fact("Time in state", report.Span(s.Now.Sub(row.Since)))
	}
	if row.Subagents > 0 {
		g.fact("Subagents", report.Count(row.Subagents))
	}
	g.fact("Last report", webAge(s.Now, row.Seen))
	out := []webGroup{g}
	if logged, ok := sessionOf(s, row.Harness, row.Session); ok {
		out = append(out, webUsage(s.Now, logged.Row))
	}
	source := webGroup{Title: "Sources"}
	if row.State != "" {
		source.note("State from the ax hooks of "+report.HarnessName(s, row.Harness), "")
	}
	if row.Requests > 0 {
		source.note("Usage from the session log", "")
	}
	return append(out, source)
}

func webRunDetail(s usage.Snapshot, runs []activity.Run, id string) []webGroup {
	for _, run := range runs {
		if run.ID != id {
			continue
		}
		g := webGroup{Title: "Run", Description: report.Clean(run.Task), Command: run.Next}
		g.fact("Run ID", run.ID)
		g.fact("State", string(run.State))
		g.fact("Project", run.Project)
		g.fact("Host", run.Host)
		g.fact("Started", webAge(s.Now, run.Started))
		g.fact("Updated", webAge(s.Now, run.Updated))
		if run.Steps.Total > 0 {
			g.metric("Completed", report.Count(run.Steps.Done)+" of "+report.Count(run.Steps.Total), "")
			g.metric("Running", report.Count(run.Steps.Running), "")
			g.metric("Failed", report.Count(run.Steps.Failed), "")
		}
		g.note(run.Error, "bad")
		return []webGroup{g, {Title: "Sources", Description: "The run record in the project's ax state"}}
	}
	return nil
}

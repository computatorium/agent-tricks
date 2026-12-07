package dash

import (
	"slices"
	"strings"

	"agenttricks/internal/activity"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const (
	bodyIndent    = 2
	briefQuestion = 60
)

// Columns that go first when a table does not fit, least useful first.
var (
	sessionDrops = []string{"model", "session", "for", "harness", "project"}
	runDrops     = []string{"host", "project", "updated", "steps"}
)

// workLines is the agents screen: what is working or waiting now, the
// sessions and ax runs behind it, what keeps the machine awake and the newest
// research briefs. Empty sections can offer the command that fills them. The row
// at index sel, counting the sessions and then the runs, is marked; anchors
// are the lines of the rows, in that order.
func workLines(theme tui.Theme, s usage.Snapshot, w activity.Overview, width, sel int) (lines []line, anchors []int) {
	lines = sectionHead(theme, "Now", false)
	if !w.Loaded {
		reading := "reading sessions, runs and keep-awake" + theme.Glyph(tui.GlyphEllipsis)
		return append(lines, proseLines(theme, report.P(report.ToneDim, reading), width)...), nil
	}
	lines = append(lines, nowLines(theme, s, w, width)...)
	rows := report.WorkRows(s, w, s.Now)
	lines = append(lines, sectionHead(theme, "Sessions", true)...)
	anchors = anchorsFor(len(lines), len(rows))
	lines = append(lines, sessionLines(theme, s, w, rows, width, sel)...)
	lines = append(lines, sectionHead(theme, "ax runs", true)...)
	anchors = append(anchors, anchorsFor(len(lines), len(w.Runs))...)
	lines = append(lines, runSection(theme, w, s, width, sel-len(rows))...)
	lines = append(lines, sectionHead(theme, "Keep-awake", true)...)
	lines = append(lines, awakeLines(theme, w, s, width)...)
	lines = append(lines, sectionHead(theme, "Research", true)...)
	lines = append(lines, briefLines(theme, w, width)...)
	return lines, anchors
}

// sectionHead is a heading, after a blank line unless it is the first.
func sectionHead(theme tui.Theme, title string, gap bool) []line {
	head := textLine(theme, report.ToneStrong, title)
	if gap {
		return []line{nil, head}
	}
	return []line{head}
}

// indented is a line moved right by the body indent.
func indented(l line) line {
	return append(line{{Text: strings.Repeat(" ", bodyIndent)}}, l...)
}

// proseLines wraps toned text to the width, every line indented.
func proseLines(theme tui.Theme, text report.Parts, width int) []line {
	var out []line
	for _, wrapped := range report.Wrap(text, max(width-bodyIndent, 1)) {
		out = append(out, indented(spans(theme, wrapped)))
	}
	return out
}

// hintLine is a dim sentence followed by the command that acts on it.
func hintLine(theme tui.Theme, text, command string, width int) []line {
	return proseLines(theme, append(report.P(report.ToneDim, text+report.Dot(theme.Unicode)), report.P(report.ToneAccent, command)...), width)
}

func nowLines(theme tui.Theme, s usage.Snapshot, w activity.Overview, width int) []line {
	var out []line
	summary := report.WorkSummary(s, w, s.Now, theme.Unicode)
	if len(summary) == 0 {
		summary = report.P(report.ToneDim, "nothing is working, waiting or unfinished")
	}
	out = append(out, proseLines(theme, summary, width)...)
	if burn := s.Stats.Burn; burn > 0 {
		text := "burn " + report.Money(burn) + "/h" + report.Dot(theme.Unicode) + report.Count(s.Stats.Active) + " " + report.Plural(s.Stats.Active, "session") + " active"
		out = append(out, proseLines(theme, report.P(report.ToneDim, text), width)...)
	}
	for _, note := range w.Notes {
		out = append(out, proseLines(theme, report.P(report.ToneWarn, note), width)...)
	}
	return out
}

func sessionLines(theme tui.Theme, s usage.Snapshot, w activity.Overview, rows []report.WorkRow, width, sel int) []line {
	var out []line
	if len(rows) > 0 {
		out = tableLines(theme, fitTable(report.SessionTable(rows, s.Now, theme.Unicode), sessionDrops, width), bodyIndent)
		markRow(out, sel)
	}
	switch {
	case len(w.Live) == 0 && len(w.Hooks) == 0:
		out = append(out, hintLine(theme, "no session has reported through hooks yet", "ax hook on", width)...)
	case len(w.Live) == 0:
		out = append(out, proseLines(theme, report.P(report.ToneDim, "no live sessions"), width)...)
	case len(rows) == 0:
		out = append(out, proseLines(theme, report.P(report.ToneDim, "no session was active in the last hour"), width)...)
	}
	return out
}

func runSection(theme tui.Theme, w activity.Overview, s usage.Snapshot, width, sel int) []line {
	if len(w.Runs) == 0 {
		return hintLine(theme, "no ax runs yet", "ax plan TASK", width)
	}
	out := tableLines(theme, fitTable(report.RunTable(w.Runs, s.Now, theme.Unicode, false), runDrops, width), bodyIndent)
	markRow(out, sel)
	for _, run := range w.Runs {
		if run.Next == "" || run.State == activity.RunCompleted {
			continue
		}
		task := tui.Truncate(report.Clean(run.Task), 24, theme.Glyph(tui.GlyphEllipsis))
		text := append(report.P(report.ToneDim, task+report.Dot(theme.Unicode)), report.P(report.ToneAccent, run.Next)...)
		out = append(out, proseLines(theme, text, width)...)
	}
	return out
}

func awakeLines(theme tui.Theme, w activity.Overview, s usage.Snapshot, width int) []line {
	state := w.Awake
	if !state.Held {
		out := hintLine(theme, "off", "ax awake on", width)
		if len(state.Unsupported) > 0 {
			out = append(out, proseLines(theme, report.P(report.ToneWarn, "not available: "+strings.Join(namesOf(state.Unsupported), ", ")), width)...)
		}
		return out
	}
	text := append(report.P(report.ToneGood, "held"), report.P(report.ToneDim, report.Dot(theme.Unicode)+strings.Join(namesOf(state.Targets), ", "))...)
	if !state.Until.IsZero() {
		text = append(text, report.P(report.ToneDim, report.Dot(theme.Unicode)+"until "+state.Until.Local().Format("15:04"))...)
	}
	out := proseLines(theme, text, width)
	if state.Paused != "" {
		out = append(out, proseLines(theme, report.P(report.ToneWarn, "paused: "+state.Paused), width)...)
	}
	for _, owner := range state.Owners {
		out = append(out, proseLines(theme, report.P(report.ToneDim, "for "+owner.Name+" since "+report.Span(s.Now.Sub(owner.Since))+" ago"), width)...)
	}
	return out
}

func briefLines(theme tui.Theme, w activity.Overview, width int) []line {
	if len(w.Briefs) == 0 {
		return hintLine(theme, "no saved research", "ax research QUESTION", width)
	}
	t := report.Table{Columns: []report.Column{{Title: "project"}, {Title: "brief"}, {Title: "question"}}}
	for _, b := range w.Briefs {
		question := tui.Truncate(report.Clean(b.Question), briefQuestion, theme.Glyph(tui.GlyphEllipsis))
		t.Rows = append(t.Rows, []report.Parts{report.P(report.ToneNormal, report.ProjectName(b.Project)), report.P(report.ToneStrong, b.ID), report.P(report.ToneNormal, question)})
	}
	return tableLines(theme, fitTable(t, []string{"question", "project"}, width), bodyIndent)
}

// workSummary is the agents screen in one dense line for the overview: the
// counts, then up to limit-1 lines for the unfinished runs with the command
// that continues each. It is empty when nothing is going on.
func workSummary(theme tui.Theme, s usage.Snapshot, w activity.Overview, width, limit int) []line {
	summary := report.WorkSummary(s, w, s.Now, theme.Unicode)
	if len(summary) == 0 || limit < 0 {
		return nil
	}
	out := []line{spans(theme, summary.Cut(width, theme.Glyph(tui.GlyphEllipsis)))}
	for _, run := range w.Unfinished() {
		if limit > 0 && len(out) >= limit {
			break
		}
		if run.Next == "" {
			continue
		}
		out = append(out, spans(theme, report.P(report.ToneAccent, run.Next).Cut(width, theme.Glyph(tui.GlyphEllipsis))))
	}
	return out
}

// fitTable drops columns, in the order of drops, until the table fits width.
func fitTable(t report.Table, drops []string, width int) report.Table {
	for _, title := range drops {
		if tableWidth(t)+bodyIndent <= width {
			break
		}
		at := slices.IndexFunc(t.Columns, func(c report.Column) bool { return c.Title == title })
		if at < 0 {
			continue
		}
		t = withoutColumn(t, at)
	}
	return t
}

func withoutColumn(t report.Table, at int) report.Table {
	out := report.Table{Columns: slices.Delete(slices.Clone(t.Columns), at, at+1)}
	for _, row := range t.Rows {
		out.Rows = append(out.Rows, slices.Delete(slices.Clone(row), at, at+1))
	}
	return out
}

// tableWidth is the columns tableLines uses, without the indent.
func tableWidth(t report.Table) int {
	total := 0
	for i, c := range t.Columns {
		widest := tui.TextWidth(c.Title)
		for _, row := range t.Rows {
			widest = max(widest, row[i].Width())
		}
		total += widest + 2
	}
	return total - 2
}

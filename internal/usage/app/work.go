package app

import (
	"context"
	"strings"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/awake"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// ActivitySource reads the overview of work in progress; *activity.Reader is
// the real one.
type ActivitySource interface {
	Read(ctx context.Context) (activity.Overview, error)
}

// activitySource is the request's reader, or the real one for its project.
func (r Request) activitySource() ActivitySource {
	if r.Activity != nil {
		return r.Activity
	}
	return activity.NewReader(activity.Options{Current: r.Project})
}

// activityDocument is the JSON of ax usage activity: the overview, with each
// session once, as its hooks and its log describe it together.
type activityDocument struct {
	At       time.Time        `json:"at"`
	Sessions []report.WorkRow `json:"sessions"`
	Runs     []activity.Run   `json:"runs"`
	Awake    awake.State      `json:"awake"`
	Briefs   []activity.Brief `json:"briefs"`
	Hooks    []string         `json:"hooks"`
	Notes    []string         `json:"notes,omitempty"`
}

func newActivityDocument(w activity.Overview, rows []report.WorkRow) activityDocument {
	return activityDocument{At: w.At, Sessions: orEmpty(rows), Runs: orEmpty(w.Runs), Awake: w.Awake,
		Briefs: orEmpty(w.Briefs), Hooks: orEmpty(w.Hooks), Notes: w.Notes}
}

// orEmpty keeps a JSON list a list when there is nothing in it.
func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// workJSON writes the document of the activity or tips view.
func workJSON(ctx context.Context, r Request, view View, s usage.Snapshot) error {
	w, err := r.activitySource().Read(ctx)
	if err != nil {
		return err
	}
	if view == ViewTips {
		return writeSafeJSON(r.Out, tipList(r, s, w))
	}
	return writeSafeJSON(r.Out, newActivityDocument(w, report.WorkRows(s, w, s.Now)))
}

// tipList is every tip that applies and is not hidden; never nil, so JSON is [].
func tipList(r Request, s usage.Snapshot, w activity.Overview) []tips.Tip {
	return orEmpty(tips.For(tips.Facts{Snapshot: s, Work: w, Option: r.Settings.Option}, 0))
}

// showWork prints the activity or tips view for people and agents.
func showWork(ctx context.Context, r Request, view View, s usage.Snapshot) error {
	w, err := r.activitySource().Read(ctx)
	if err != nil {
		return err
	}
	if view == ViewTips {
		showTips(r, tipList(r, s, w))
		return nil
	}
	showActivity(r, s, w)
	return nil
}

func showTips(r Request, list []tips.Tip) {
	p := r.Out
	if len(list) == 0 {
		p.Line("no tips")
		return
	}
	unicode := p.Caps().Unicode
	for _, t := range list {
		p.Line("%s", TipLine(t, t.Do, 0, unicode).Paint(p))
	}
}

func showActivity(r Request, s usage.Snapshot, w activity.Overview) {
	p, unicode := r.Out, r.Out.Caps().Unicode
	if summary := report.WorkSummary(s, w, s.Now, unicode); len(summary) > 0 {
		p.Line("%s", summary.Paint(p))
	} else {
		p.Line("nothing is working, waiting or unfinished")
	}
	rows := report.WorkRows(s, w, s.Now)
	if len(rows) > 0 {
		p.Line("")
		p.Heading("Sessions")
		p.Line("")
		report.WriteTable(p, report.SessionTable(rows, s.Now, unicode))
	}
	if len(w.Runs) > 0 {
		p.Line("")
		p.Heading("ax runs")
		p.Line("")
		report.WriteTable(p, report.RunTable(w.Runs, s.Now, unicode, true))
	}
	for _, note := range w.Notes {
		p.Note(note)
	}
}

// TipLine is one tip on one line: its level mark, its text, then tail, which
// is the command or key that acts on it. When width is above zero and the line
// is wider, the text is cut with the terminal's ellipsis, never the tail.
func TipLine(t tips.Tip, tail string, width int, unicode bool) report.Parts {
	theme := tui.Theme{Unicode: unicode}
	tone, mark := report.ToneDim, theme.Glyph(tui.GlyphDot)
	switch t.Level {
	case tips.LevelWarn:
		tone, mark = report.ToneWarn, "!"
	case tips.LevelAct:
		tone, mark = report.ToneAccent, theme.Glyph(tui.GlyphArrow)
	}
	head, join := report.P(tone, mark+" "), report.Dot(unicode)
	room := width - head.Width() - tui.TextWidth(join) - tui.TextWidth(tail)
	text := strings.ReplaceAll(report.Clean(t.Text), tips.Sep, join)
	if width > 0 && tui.TextWidth(text) > room {
		text = tui.Truncate(text, room, theme.Glyph(tui.GlyphEllipsis))
	}
	if text == "" {
		return append(head, report.P(report.ToneAccent, tail)...)
	}
	line := append(head, report.P(report.ToneNormal, text)...)
	line = append(line, report.P(report.ToneDim, join)...)
	return append(line, report.P(report.ToneAccent, tail)...)
}

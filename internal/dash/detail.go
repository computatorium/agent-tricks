package dash

import (
	"strings"

	"agenttricks/internal/activity"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const (
	fieldLabelWidth = 14
	detailBarWidth  = 10
)

// detailTitle is the name of the row a detail pane shows.
func detailTitle(s usage.Snapshot, logins loginView, d drill) string {
	switch d.dimension {
	case usage.DimProvider:
		return report.ProviderName(d.value)
	case usage.DimAccount:
		if a, ok := accountRecord(s, logins, d.value); ok && a.Display() != "" {
			return report.Clean(a.Display())
		}
		return report.AccountLabel(s, d.value)
	case usage.DimSession:
		if _, id, ok := splitWork(d.value); ok {
			d.value = id
		}
		return report.ShortID(report.SessionID(d.value))
	case usage.DimProject:
		return report.ProjectName(d.value)
	case dimWork:
		harness, id, _ := splitWork(d.value)
		return report.HarnessName(s, harness) + " " + report.ShortID(id)
	case dimRun:
		return "ax run " + d.value
	}
	return report.Clean(d.value)
}

// detailLines renders wrapped terminal details for a row. Provenance follows
// the measurements when the row has a Sources section.
func detailLines(theme tui.Theme, s usage.Snapshot, w activity.Overview, logins loginView, d drill, width int) []line {
	p := &pane{theme: theme, width: width, snap: s, activity: w, logins: logins}
	switch d.dimension {
	case usage.DimProvider:
		p.provider(d.value)
	case usage.DimAccount:
		p.account(d.value)
	case usage.DimModel:
		p.model(d.value)
	case usage.DimSession:
		p.session(d.value)
	case usage.DimProject:
		p.project(d.value)
	case dimWork:
		p.work(d.value)
	case dimRun:
		p.run(d.value)
	default:
		p.gone()
	}
	return p.out
}

// pane builds the lines of a detail pane.
type pane struct {
	theme    tui.Theme
	width    int
	snap     usage.Snapshot
	activity activity.Overview
	logins   loginView
	out      []line
}

func (p *pane) unicode() bool { return p.theme.Unicode }

func (p *pane) section(title string) {
	p.out = append(p.out, nil, textLine(p.theme, report.ToneStrong, title))
}

func (p *pane) prose(text report.Parts) { p.out = append(p.out, proseLines(p.theme, text, p.width)...) }

func (p *pane) gone() {
	p.prose(report.P(report.ToneDim, "this row is no longer in the data; Esc goes back"))
}

// field is a label with its value beside it, the value wrapped in the room
// that is left and continued under itself.
func (p *pane) field(label string, value report.Parts) {
	labelWidth := min(fieldLabelWidth, max(p.width/3, 6))
	for i, wrapped := range report.Wrap(value, max(p.width-bodyIndent-labelWidth-1, 1)) {
		l := line{{Text: strings.Repeat(" ", bodyIndent)}}
		if i == 0 {
			l = append(l, tui.Span{Text: tui.Pad(label, labelWidth+1, tui.AlignLeft, ""), Style: p.theme.Dim})
		} else {
			l = append(l, tui.Span{Text: strings.Repeat(" ", labelWidth+1)})
		}
		p.out = append(p.out, append(l, spans(p.theme, wrapped)...))
	}
}

func (p *pane) text(label, value string) {
	if value != "" {
		p.field(label, report.P(report.ToneNormal, value))
	}
}

func (p *pane) warn(text string) { p.prose(report.P(report.ToneWarn, text)) }

// dim is a quiet line, as the Sources section is made of.
func (p *pane) dim(text string) { p.prose(report.P(report.ToneDim, text)) }

// rowFields shows what a usage row holds.
func (p *pane) rowFields(row usage.Row) {
	u := p.unicode()
	p.text("tokens", report.Tokens(row.Tokens()))
	p.text("requests", report.Count(row.Requests))
	p.text("cost", report.RowCost(row, u))
	if row.UnpricedRequests > 0 {
		p.text("unpriced", report.Count(row.UnpricedRequests)+" "+report.Plural(row.UnpricedRequests, "request"))
	}
	if row.Metered > 0 || row.Subscription > 0 {
		p.text("billing", report.Money(row.Metered)+" metered"+report.Dot(u)+report.Money(row.Subscription)+" of plan value")
	}
	if row.Requests > 0 {
		p.text("per request", report.CostCell(row.Priced, row.CostPerRequest(), u))
		p.text("cache hit", report.Percent(row.CacheHit()))
		p.text("context", "largest "+report.Tokens(row.MaxContext)+report.Dot(u)+"mean "+report.Tokens(row.MeanContext()))
	}
	if row.Output > 0 && row.Reasoning > 0 {
		p.text("reasoning", report.Percent(float64(row.Reasoning)/float64(row.Output))+" of output")
	}
	if row.SubagentCost > 0 {
		p.text("subagents", report.Percent(row.SubagentShare())+" of cost"+report.Dot(u)+report.Count(row.SubagentRequests)+" requests")
	}
	if !row.Last.IsZero() {
		p.text("last active", report.Span(p.snap.Now.Sub(row.Last))+" ago")
	}
}

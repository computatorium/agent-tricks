package dash

import (
	"fmt"
	"strings"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
	"agenttricks/internal/usage/report"
)

const planLabelWidth = 12

// planLines leads with observed limits and puts static comparisons behind Sources.
func planLines(theme tui.Theme, s usage.Snapshot, width int, sources bool) []line {
	var lines []line
	plans := view.Plans(s)
	options := report.PlanOptions{Now: s.Now, BarWidth: min(max(width-70, 8), 30), Detail: report.DetailCredits, Unicode: theme.Unicode}
	for _, plan := range plans {
		if !observedPlan(plan) {
			continue
		}
		for _, e := range observedPlanRows(s, plan, options) {
			lines = append(lines, entryLine(theme, e, planLabelWidth))
		}
		lines = append(lines, nil)
	}
	if len(lines) == 0 {
		lines = append(lines, textLine(theme, report.ToneStrong, "No limit readings"))
		if s.Offline {
			lines = append(lines, proseLines(theme, report.P(report.ToneDim, "Offline mode uses limits found in local logs."), width)...)
		} else {
			lines = append(lines, proseLines(theme, report.P(report.ToneDim, "ax usage setup shows which accounts can report limits."), width)...)
		}
	}
	if !s.Forecast.Month.IsZero() && (s.Forecast.MonthToDate != 0 || s.Forecast.MonthEnd != 0 || len(s.Budgets) > 0) {
		lines = append(lines, forecastLines(theme, s, width)...)
	}
	if sources {
		lines = append(lines, sourceLines(theme, s, width)...)
	}
	return lines
}

func observedPlan(p usage.Plan) bool {
	return len(p.Windows) > 0 || len(p.Credits) > 0 || p.HitCount() > 0 || p.MeasuredWeeks > 0 || p.Problem != ""
}

func observedPlanRows(s usage.Snapshot, p usage.Plan, options report.PlanOptions) []report.Entry {
	if p.State == usage.ReadingLocal && len(p.Windows) > 0 {
		p.Problem = "" // the dashboard has a local reading despite the failed query
	}
	if p.Tier == "unavailable" {
		p.Tier = "plan" // the reading status already says it is unavailable
	}
	rows := report.PlanRows(p, options)
	if p.Account != "" {
		rows[0].Value = append(rows[0].Value, report.P(report.ToneDim,
			report.Dot(options.Unicode)+report.AccountLabel(s, p.Account))...)
	}
	if week, ok := report.WeeksRow(p, options.Unicode, false); ok {
		rows = append(rows, week)
	}
	if hits := p.HitCount(); hits > 0 {
		rows = append(rows, report.Entry{Label: report.P(report.ToneNormal, "  limit hits"),
			Value: report.P(report.ToneWarn, fmt.Sprintf("%d in the last 30 days", hits))})
	}
	return rows
}

// sourceLines are the provenance of the plans, in the form the detail pane
// gives it: for each plan its notes, and for each provider where its rules
// were read from and what no official page confirmed. Every line is wrapped.
func sourceLines(theme tui.Theme, s usage.Snapshot, width int) []line {
	p := &pane{theme: theme, width: width, snap: s}
	p.out = append(p.out, textLine(theme, report.ToneNormal, ""), textLine(theme, report.ToneStrong, "Sources"))
	seen := map[string]bool{}
	if stale, ok := report.StaleFactsLine(s, theme.Unicode); ok {
		p.prose(stale)
	}
	plans := view.Plans(s)
	for _, plan := range plans {
		for _, note := range plan.Notes {
			p.dim(report.ProviderName(plan.Provider) + " note: " + note)
		}
		info, ok := provider.Lookup(plan.Provider)
		if len(plan.Options) > 0 {
			label := strings.TrimSpace(plan.Name + " " + plan.Tier)
			p.prose(report.P(report.ToneStrong, label+" tier comparison"))
			p.prose(report.Advice(plan, theme.Unicode))
			p.out = append(p.out, tableLines(theme, report.OptionsTable(plan, theme.Unicode), 2)...)
		}
		if !ok || seen[plan.Provider] {
			continue
		}
		seen[plan.Provider] = true
		p.prose(report.P(report.ToneStrong, info.Name))
		p.sources(info)
	}
	if len(p.out) == 2 {
		p.dim("Plan tiers and billing rules: ax help usage")
	}
	return p.out
}

// forecastLines say what the month will cost at the recent rate.
func forecastLines(theme tui.Theme, s usage.Snapshot, width int) []line {
	f := s.Forecast
	lines := []line{textLine(theme, report.ToneNormal, ""), textLine(theme, report.ToneStrong, "Spend forecast")}
	text := fmt.Sprintf("%s so far this month, %s by %s at the last 7 days' pace (%s a day)",
		report.Money(f.MonthToDate), report.Money(f.MonthEnd), f.Month.AddDate(0, 0, -1).Format("2 Jan"), report.Money(f.DailyMean))
	lines = append(lines, proseLines(theme, report.P(report.ToneNormal, text), width)...)
	for _, status := range s.Budgets {
		tone := report.ToneDim
		switch status.Level {
		case usage.BudgetWarn:
			tone = report.ToneWarn
		case usage.BudgetExceeded:
			tone = report.ToneBad
		}
		text := fmt.Sprintf("%s budget %s of %s%sforecast %s",
			status.Period, report.Money(status.Spent), report.Money(status.Limit), report.Dot(theme.Unicode), report.Money(status.Forecast))
		lines = append(lines, proseLines(theme, report.P(tone, text), width)...)
	}
	return lines
}

func (m *model) drawPlans(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	lines := m.linesFor(screenPlans, theme, r.W, func() []line { return planLines(theme, m.snap, r.W, m.sources) })
	m.scroll[screenPlans] = drawLines(b, r, theme, lines, m.scroll[screenPlans])
}

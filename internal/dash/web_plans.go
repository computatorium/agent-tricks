package dash

import (
	"fmt"
	"strings"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
	"agenttricks/internal/usage/report"
)

func webPlans(s usage.Snapshot, sources bool) []webGroup {
	plans := view.Plans(s)
	var out []webGroup
	for _, plan := range plans {
		if observedPlan(plan) {
			out = append(out, webPlan(s, plan))
		}
	}
	if len(out) == 0 {
		g := webGroup{Empty: "No limit readings"}
		if s.Offline {
			g.Description = "Offline mode uses limits found in local logs."
		} else {
			g.Description = "See which accounts can report limits."
			g.Command = "ax usage setup"
		}
		out = append(out, g)
	}
	if f := s.Forecast; !f.Month.IsZero() && (f.MonthToDate != 0 || f.MonthEnd != 0 || len(s.Budgets) > 0) {
		out = append(out, webForecast(s))
	}
	if sources {
		out = append(out, webPlanSources(s, plans))
	}
	return out
}

func webPlan(s usage.Snapshot, p usage.Plan) webGroup {
	g := webGroup{Title: p.Name}
	if p.Tier != "unavailable" {
		g.fact("Tier", p.Tier)
	}
	if p.Account != "" {
		g.fact("Account", report.AccountLabel(s, p.Account))
		g.webDrill = webDrill{usage.DimAccount, p.Account}
	}
	if p.HasPrice {
		g.fact("Monthly price", report.Price(p.Price))
	}
	g.fact("Reading", string(p.State))
	g.fact("Read", webAge(s.Now, p.Seen))
	if p.State != usage.ReadingLocal || len(p.Windows) == 0 {
		g.note(p.Problem, "warn")
	}
	g.limits(s.Now, p.Windows, p.Credits)
	if hits := p.HitCount(); hits > 0 {
		g.metric("Limit hits in the last 30 days", report.Count(hits), "warn")
	}
	if weeks := webPlanWeeks(p); weeks.Table != nil {
		g.Groups = append(g.Groups, weeks)
	}
	return g
}

func webPlanWeeks(p usage.Plan) webGroup {
	g := webGroup{Title: "Weekly limit use"}
	for _, week := range p.Weeks {
		if week.Known {
			g.Table = webDataTable(webColumn{Title: "Week"}, webColumn{Title: "Limit used", Right: true})
			break
		}
	}
	if g.Table == nil {
		return g
	}
	if p.Estimated {
		g.Description = "Partly estimated from the usage logs."
	}
	for i, week := range p.Weeks {
		used := "Unknown"
		if week.Known {
			used = report.Percent(week.Used)
		}
		period := "This week"
		if ago := len(p.Weeks) - 1 - i; ago > 0 {
			period = fmt.Sprintf("%d %s ago", ago, report.Plural(ago, "week"))
		}
		entry := g.Table.addRow(drill{}, period, used)
		entry.number(0, float64(i))
		entry.number(1, week.Used)
	}
	return g
}

func webForecast(s usage.Snapshot) webGroup {
	f := s.Forecast
	g := webGroup{Title: "Spend forecast"}
	g.metric("Month to date", report.Money(f.MonthToDate), "")
	g.metric("By "+f.Month.AddDate(0, 0, -1).Format("2 Jan"), report.Money(f.MonthEnd), "")
	g.metric("Daily average over 7 days", report.Money(f.DailyMean), "")
	for _, b := range s.Budgets {
		budget := webGroup{Title: string(b.Period) + " budget"}
		tone := ""
		switch b.Level {
		case usage.BudgetWarn:
			tone = "warn"
		case usage.BudgetExceeded:
			tone = "bad"
		}
		budget.metric("Spent", report.Money(b.Spent), tone)
		budget.fact("Limit", report.Money(b.Limit))
		budget.fact("Forecast", report.Money(b.Forecast))
		if !b.Ends.IsZero() {
			budget.fact("Period ends", b.Ends.Local().Format("2 Jan"))
		}
		g.Groups = append(g.Groups, budget)
	}
	return g
}

func webPlanSources(s usage.Snapshot, plans []usage.Plan) webGroup {
	g := webGroup{Title: "Sources"}
	if s.FactsStale {
		g.note("Tier prices and allowances are old. See ax help usage.", "warn")
	}
	seen := make(map[string]bool)
	for _, p := range plans {
		if len(p.Notes) > 0 {
			notes := webGroup{Title: report.ProviderName(p.Provider) + " plan notes"}
			for _, note := range p.Notes {
				notes.note(note, "")
			}
			g.Groups = append(g.Groups, notes)
		}
		if len(p.Options) > 0 {
			g.Groups = append(g.Groups, webTierComparison(p))
		}
		if info, ok := provider.Lookup(p.Provider); ok && !seen[p.Provider] {
			seen[p.Provider] = true
			g.Groups = append(g.Groups, webProviderSources(info))
		}
	}
	if len(g.Groups)+len(g.Notes) == 0 {
		g.Description = "Plan tiers and billing rules"
		g.Command = "ax help usage"
	}
	return g
}

func webTierComparison(p usage.Plan) webGroup {
	g := webGroup{Title: strings.TrimSpace(p.Name+" "+p.Tier) + " tier comparison", Description: report.Advice(p, true).Plain()}
	t := webDataTable(webColumn{Title: "Tier"}, webColumn{Title: "Monthly price", Right: true},
		webColumn{Title: "Weekly allowance"}, webColumn{Title: "Estimated weekly API value", Right: true},
		webColumn{Title: "Peak week", Right: true}, webColumn{Title: "Includes"}, webColumn{Title: "Assessment"})
	for _, o := range p.Options {
		name, allowance, weekly, need := o.Name, "Unpublished", "", ""
		if o.Current {
			name += " (current)"
			allowance = "Current"
		} else if o.Multiple > 0 {
			allowance = fmt.Sprintf("%.3g× current", o.Multiple)
			if o.Basis == "measured" {
				allowance += " (measured)"
			}
		}
		if o.WeeklyValue > 0 {
			weekly = report.Money(o.WeeklyValue)
		}
		if o.HasNeed {
			need = report.Percent(o.Need)
		}
		includes := "No 5h limit"
		if o.FiveHour {
			includes = "5h limit"
		}
		if o.APICredit > 0 {
			includes += ", " + report.Price(o.APICredit) + " API credit"
		}
		row := t.addRow(drill{}, name, report.Price(o.Price), allowance, weekly, need, includes, o.Verdict)
		row.number(1, o.Price)
		multiple := o.Multiple
		if o.Current {
			multiple = 1
		}
		row.number(2, multiple)
		row.number(3, o.WeeklyValue)
		row.number(4, o.Need)
	}
	g.Table = t
	return g
}

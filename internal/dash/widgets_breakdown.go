package dash

import (
	"cmp"
	"slices"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/login"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func rankingWidget(s usage.Snapshot, by report.By, empty string) WidgetData {
	rows := report.BreakdownRows(s, by)
	if len(rows) == 0 {
		return WidgetData{Empty: empty}
	}
	data := WidgetData{}
	for _, item := range rows[:min(len(rows), widgetRowLimit)] {
		name := item.Name
		if by == report.ByProject && name != "(no project)" {
			name = report.ProjectName(name)
		}
		row := item.Row
		result := WidgetRow{Target: widgetTarget(usage.Dimension(by), item.Key), Label: name, Detail: report.Tokens(row.Tokens()) + " tokens", Value: row.Cost, Unit: unitMoney}
		if row.Priced == usage.PricedNone {
			result.Detail += " · unpriced"
			result.Unit = ""
		} else if row.UnpricedRequests > 0 {
			result.Detail += " · " + report.Count(row.UnpricedRequests) + " unpriced " + report.Plural(row.UnpricedRequests, "request")
		} else if row.Priced == usage.PricedApprox {
			result.Detail += " · estimated"
		}
		data.Rows = append(data.Rows, result)
	}
	return data
}

func limitsWidget(s usage.Snapshot) WidgetData {
	type limit struct {
		account string
		state   usage.ReadingState
		window  usage.Window
	}
	var windows []limit
	for _, plan := range view.Plans(s) {
		label := report.AccountLabel(s, plan.Account)
		for _, window := range plan.Windows {
			windows = append(windows, limit{label, plan.State, window})
		}
	}
	slices.SortStableFunc(windows, func(a, b limit) int {
		return cmp.Or(cmp.Compare(b.window.Used, a.window.Used), a.window.Resets.Compare(b.window.Resets), cmp.Compare(a.account, b.account), cmp.Compare(a.window.Label, b.window.Label))
	})
	data := WidgetData{}
	for _, limit := range windows[:min(len(windows), widgetRowLimit)] {
		quota := widgetQuota(limit.account, limit.state, limit.window)
		detail := limit.account
		if gift := limit.window.GiftedReset; gift != nil {
			data.Rows = append(data.Rows, WidgetRow{Quota: quota, Label: limit.window.Label, Detail: detail + " · gifted reset " + gift.In(s.Now.Location()).Format("Jan 2 15:04 MST") + " · awaiting reading"})
			continue
		}
		if limit.state == usage.ReadingStale {
			detail += " · stale reading"
		}
		if !limit.window.Resets.IsZero() {
			detail += " · resets " + limit.window.Resets.In(s.Now.Location()).Format("Jan 2 15:04 MST")
		}
		data.Rows = append(data.Rows, WidgetRow{Quota: quota, Label: limit.window.Label, Detail: detail, Value: limit.window.Used * 100, Unit: unitPercent})
	}
	if len(data.Rows) == 0 {
		data.Empty = "No observed account limits"
	}
	return data
}

func budgetsWidget(s usage.Snapshot) WidgetData {
	data := WidgetData{}
	for _, budget := range s.Budgets {
		if budget.Limit <= 0 {
			continue
		}
		detail := report.Money(budget.Spent) + " of " + report.Money(budget.Limit)
		if budget.Forecast > budget.Limit {
			detail += " · forecast " + report.Money(budget.Forecast)
		}
		data.Rows = append(data.Rows, WidgetRow{Budget: &WidgetBudget{budget.Spent, budget.Limit, budget.Forecast, budget.Ends}, Label: string(budget.Period), Detail: detail, Value: budget.Spent / budget.Limit * 100, Unit: unitPercent})
	}
	if s.Forecast.MonthEnd > 0 {
		data.Metrics = append(data.Metrics, WidgetMetric{"Month-end estimate", s.Forecast.MonthEnd, unitMoney})
	}
	if len(data.Rows)+len(data.Metrics) == 0 {
		data.Empty = "Set a budget with ax config set usage.budget.monthly AMOUNT"
	}
	return data
}

func inventoryWidget(s usage.Snapshot) WidgetData {
	var detected, readable int
	data := WidgetData{}
	for _, harness := range view.Harnesses(s) {
		detected++
		if harness.Requests > 0 {
			readable++
		}
		if len(data.Rows) < widgetRowLimit {
			data.Rows = append(data.Rows, WidgetRow{
				Label: report.HarnessName(s, harness.ID), Detail: report.Count(harness.Files) + " " + report.Plural(harness.Files, "log file"),
				Value: float64(harness.Requests), Unit: report.Plural(harness.Requests, "request"),
			})
		}
	}
	if detected == 0 {
		return WidgetData{Empty: "No detected harnesses or session logs"}
	}
	data.Metrics = []WidgetMetric{{"Detected", float64(detected), unitCount}, {"With recorded usage", float64(readable), unitCount}}
	return data
}

func accountsWidget(s usage.Snapshot, logins []login.HarnessStatus) WidgetData {
	accounts := view.Accounts(s, logins)
	if len(accounts) == 0 {
		return WidgetData{Empty: "No accounts in this view"}
	}
	data := WidgetData{Metrics: []WidgetMetric{{"Accounts", float64(len(accounts)), unitCount}}}
	for _, account := range accounts[:min(len(accounts), widgetRowLimit)] {
		detail := string(account.Kind)
		if account.RegistryOnly {
			detail = report.HarnessName(s, account.Harness) + " · " + string(account.Listed.Login)
		} else if account.Reading.State != "" {
			detail += " · " + string(account.Reading.State)
		}
		label := account.Display()
		if label == "" {
			label = account.Key
		}
		data.Rows = append(data.Rows, WidgetRow{Target: widgetTarget(usage.DimAccount, account.Key), Label: label, Detail: detail})
	}
	return data
}

func sessionsWidget(s usage.Snapshot) WidgetData {
	if len(s.Stats.Sessions) == 0 {
		return WidgetData{Empty: "No recorded sessions in this period"}
	}
	rows := slices.Clone(s.Stats.Sessions)
	slices.SortFunc(rows, func(a, b usage.SessionRow) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.ID, b.ID))
	})
	data := WidgetData{}
	for _, row := range rows[:min(len(rows), widgetRowLimit)] {
		data.Rows = append(data.Rows, WidgetRow{
			Target: widgetTarget(usage.DimSession, sessionValue(row)), Label: report.ProjectName(row.Project), Detail: report.HarnessName(s, row.Harness) + " · " + row.Model,
			Value: float64(row.Requests), Unit: report.Plural(row.Requests, "request"),
		})
	}
	return data
}

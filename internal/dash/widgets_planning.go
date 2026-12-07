package dash

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/dash/layout"
	"agenttricks/internal/dash/view"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func billingWidget(s usage.Snapshot) WidgetData {
	b := s.Spend
	if b == (usage.Spend{}) {
		return WidgetData{Empty: "No billing amounts in the selected period"}
	}
	data := WidgetData{Metrics: []WidgetMetric{{"Estimated paid", b.Paid(), unitMoney}}}
	if b.HasReported {
		data.Rows = append(data.Rows, WidgetRow{Label: "Provider-reported charges", Value: b.Reported, Unit: unitMoney})
	}
	data.Rows = append(data.Rows, WidgetRow{Label: "Other metered requests", Value: b.Metered - b.MeteredCovered - b.MeteredUnattributed, Unit: unitMoney}, WidgetRow{Label: "Prorated plan fees", Value: b.SubscriptionFees, Unit: unitMoney})
	if b.MeteredUnattributed > 0 {
		data.Rows = append(data.Rows, WidgetRow{Label: "Estimated usage possibly already billed", Value: b.MeteredUnattributed, Unit: unitMoney})
	}
	if b.Unknown > 0 {
		data.Empty = report.Money(b.Unknown) + " of usage has unknown billing"
	}
	return data
}

func outlookWidget(s usage.Snapshot) WidgetData {
	f := s.Forecast
	if !f.HasHistory && f.MonthEnd == 0 && f.MonthToDate == 0 && f.DailyMean == 0 {
		return WidgetData{Empty: "No month-to-date spending history"}
	}
	basis := "metered requests"
	if f.Basis == usage.BudgetValue {
		basis = "usage at API prices"
	}
	return WidgetData{Empty: "All accounts · " + basis, Metrics: []WidgetMetric{{"Month-end estimate", f.MonthEnd, unitMoney}, {"Month to date", f.MonthToDate, unitMoney}, {"Seven-day daily mean", f.DailyMean, unitMoney}}}
}

type timelineRow struct {
	at  time.Time
	row WidgetRow
}

func windowTimelineWidget(id WidgetID, s usage.Snapshot) WidgetData {
	var timeline []timelineRow
	for _, p := range view.Plans(s) {
		for _, w := range p.Windows {
			account := report.AccountLabel(s, p.Account)
			row := WidgetRow{Quota: widgetQuota(account, p.State, w), Label: w.Label, Detail: account}
			at := w.Resets
			if w.GiftedReset != nil {
				at = *w.GiftedReset
				row.Label = w.Label + " · gifted reset"
				row.Detail += " · " + at.In(s.Now.Location()).Format("Jan 2 15:04 MST") + " · awaiting post-reset reading"
			} else if id == layout.Runway && w.Used >= 1 && w.Resets.After(s.Now) {
				row.Label = w.Label + " · limit reached"
				row.Detail += " · resets " + w.Resets.In(s.Now.Location()).Format("Jan 2 15:04 MST")
				row.Value, row.Unit = w.Used*100, unitPercent
			} else if id == layout.Runway {
				f := w.Exhaustion
				if f == nil {
					continue
				}
				if f.ExhaustsAt != nil {
					at = *f.ExhaustsAt
					row.Label = w.Label + " · out " + at.In(s.Now.Location()).Format("Jan 2 15:04")
					row.Detail += " · " + report.Span(w.Resets.Sub(at)) + " before scheduled reset"
				} else {
					row.Label = w.Label + " · through reset"
				}
				row.Value, row.Unit = f.ProjectedUsed*100, unitPercent
				row.Detail += " · projected at reset · " + string(f.Confidence) + " confidence · " + report.Count(f.Samples) + " " + report.Plural(f.Samples, "interval")
				if !f.ObservedAt.IsZero() {
					row.Detail += " · observed " + f.ObservedAt.In(s.Now.Location()).Format("Jan 2 15:04 MST")
				}
			} else {
				if at.IsZero() || !at.After(s.Now) {
					continue
				}
				row.Label = w.Label + " · " + at.In(s.Now.Location()).Format("Jan 2 15:04 MST")
				row.Value, row.Unit = w.Used*100, unitPercent
				row.Detail += " · resets in " + report.Span(at.Sub(s.Now))
			}
			if w.GiftedReset == nil && w.LastGiftedReset != nil {
				row.Detail += " · last gifted reset " + w.LastGiftedReset.In(s.Now.Location()).Format("Jan 2 15:04 MST")
			}
			if p.State == usage.ReadingStale {
				row.Detail += " · stale reading"
			}
			timeline = append(timeline, timelineRow{at, row})
		}
	}
	slices.SortFunc(timeline, func(a, b timelineRow) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.row.Label, b.row.Label), cmp.Compare(a.row.Detail, b.row.Detail))
	})
	data := WidgetData{}
	for _, item := range timeline[:min(widgetRowLimit, len(timeline))] {
		data.Rows = append(data.Rows, item.row)
	}
	if len(data.Rows) == 0 {
		data.Empty = "No upcoming reset times reported"
		if id == layout.Runway {
			data.Empty = "Waiting for enough quota readings to estimate exhaustion"
		}
	}
	return data
}

func weeklyHistoryWidget(s usage.Snapshot) WidgetData {
	data := WidgetData{}
	for _, p := range view.Plans(s) {
		if !p.HasPeak {
			continue
		}
		detail := report.Count(p.MeasuredWeeks) + " measured " + report.Plural(p.MeasuredWeeks, "week") + " · " + report.Count(p.HitCount()) + " limit " + report.Plural(p.HitCount(), "hit")
		if p.Estimated {
			detail += " · includes estimated usage"
		}
		if len(p.Weeks) > 0 {
			values := make([]string, len(p.Weeks))
			for i, w := range p.Weeks {
				values[i] = "—"
				if w.Known {
					values[i] = report.Percent(w.Used)
				}
			}
			detail += " · oldest to latest: " + strings.Join(values, " / ")
		}
		data.Rows = append(data.Rows, WidgetRow{Label: report.AccountLabel(s, p.Account), Detail: detail, Value: p.Peak * 100, Unit: unitPercent})
	}
	data.Rows = rankedRows(data.Rows)
	if len(data.Rows) == 0 {
		data.Empty = "No weekly quota history yet"
	}
	return data
}

func creditsWidget(s usage.Snapshot) WidgetData {
	data := WidgetData{}
	for _, a := range view.Accounts(s, nil) {
		for _, c := range a.Reading.Credits {
			if !c.HasBalance && !c.HasUsed && !c.HasLimit {
				continue
			}
			row := WidgetRow{Target: widgetTarget(usage.DimAccount, a.Key), Label: report.AccountLabel(s, a.Key), Detail: string(c.Kind), Value: c.Balance, Unit: c.Unit}
			switch {
			case c.HasBalance:
				row.Detail += " · remaining"
			case c.HasUsed:
				row.Value = c.Used
				row.Detail += " · used"
			default:
				row.Value = c.Limit
				row.Detail += " · limit"
			}
			if !c.Expires.IsZero() {
				row.Detail += " · expires " + c.Expires.In(s.Now.Location()).Format("Jan 2 2006")
			}
			if a.Reading.State == usage.ReadingStale {
				row.Detail += " · stale reading"
			}
			data.Rows = append(data.Rows, row)
		}
	}
	// Different currencies and provider-specific credit units cannot be summed or ranked together.
	slices.SortFunc(data.Rows, func(a, b WidgetRow) int {
		return cmp.Or(cmp.Compare(a.Label, b.Label), cmp.Compare(a.Unit, b.Unit), cmp.Compare(a.Detail, b.Detail))
	})
	data.Rows = data.Rows[:min(len(data.Rows), widgetRowLimit)]
	if len(data.Rows) == 0 {
		data.Empty = "No observed account credits or balances"
	}
	return data
}

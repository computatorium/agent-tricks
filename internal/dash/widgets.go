package dash

import (
	"slices"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/login"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const widgetRowLimit = 12

const (
	unitCount   = "count"
	unitTokens  = "tokens"
	unitMoney   = "usd"
	unitBurn    = "usd/hour"
	unitRate    = "tokens/min"
	unitPercent = "percent"
)

type Widget struct {
	Spec      WidgetSpec      `json:"spec"`
	Placement WidgetPlacement `json:"placement"`
	Data      WidgetData      `json:"data"`
}

type WidgetMetric struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
}

type WidgetRow struct {
	Work   *WidgetWork   `json:"work,omitempty"`
	Budget *WidgetBudget `json:"budget,omitempty"`
	Target *WidgetTarget `json:"target,omitempty"`
	Quota  *WidgetQuota  `json:"quota,omitempty"`
	Label  string        `json:"label"`
	Detail string        `json:"detail,omitempty"`
	Value  float64       `json:"value"`
	Unit   string        `json:"unit,omitempty"`
}

type WidgetData struct {
	Metrics      []WidgetMetric `json:"metrics,omitempty"`
	Series       []float64      `json:"series,omitempty"`
	SeriesLabel  string         `json:"series_label,omitempty"`
	FirstBucket  int64          `json:"first_bucket,omitempty"`
	BucketMillis int64          `json:"bucket_ms,omitempty"`
	SeriesStart  string         `json:"series_start,omitempty"`
	SeriesEnd    string         `json:"series_end,omitempty"`
	SeriesUnit   string         `json:"series_unit,omitempty"`
	Rows         []WidgetRow    `json:"rows,omitempty"`
	Empty        string         `json:"empty,omitempty"`
}

// Widgets projects the same snapshot and activity onto ordered, visible
// widgets for both surfaces. The caller owns the resulting slices.
func Widgets(snapshot usage.Snapshot, work activity.Overview, entries Layout) []Widget {
	return WidgetsWithLogins(snapshot, work, nil, entries)
}

func WidgetsWithLogins(snapshot usage.Snapshot, work activity.Overview, logins []login.HarnessStatus, entries Layout) []Widget {
	if entries == nil {
		entries = ResolveLayout("", snapshot, work, logins)
	}
	result := make([]Widget, 0, len(entries))
	for _, entry := range entries {
		spec, known := layout.Find(entry.ID)
		if !known || entry.Hidden {
			continue
		}
		data := widgetData(entry.ID, snapshot, work, logins)
		for i := range data.Rows {
			data.Rows[i].Label = report.Clean(data.Rows[i].Label)
			data.Rows[i].Detail = report.Clean(data.Rows[i].Detail)
		}
		result = append(result, Widget{spec, entry, data})
	}
	return result
}

func widgetData(id WidgetID, s usage.Snapshot, work activity.Overview, logins []login.HarnessStatus) WidgetData {
	switch id {
	case layout.Activity:
		return activityWidget(s, work)
	case layout.Spend:
		return spendWidget(s)
	case layout.Usage:
		return usageWidget(s.Stats)
	case layout.Trend:
		return trendWidget(s.Stats)
	case layout.Pulse:
		return pulseWidget(s.Stats)
	case layout.Models:
		return rankingWidget(s, report.ByModel, "No model usage in this period")
	case layout.Providers:
		return rankingWidget(s, report.ByProvider, "No provider usage in this period")
	case layout.Projects:
		return rankingWidget(s, report.ByProject, "No project usage in this period")
	case layout.Limits:
		return limitsWidget(s)
	case layout.Budgets:
		return budgetsWidget(s)
	case layout.Inventory:
		return inventoryWidget(s)
	case layout.Accounts:
		return accountsWidget(s, logins)
	case layout.Sessions:
		return sessionsWidget(s)
	case layout.Cache, layout.Context, layout.Reasoning, layout.Delegation, layout.UnitCost, layout.Coverage:
		return modelAnalysisWidget(id, s.Stats)
	case layout.Surfaces:
		return surfacesWidget(s)
	case layout.Velocity:
		return velocityWidget(s.Stats)
	case layout.Intensity:
		return intensityWidget(s)
	case layout.Billing:
		return billingWidget(s)
	case layout.Outlook:
		return outlookWidget(s)
	case layout.Runway, layout.Resets:
		return windowTimelineWidget(id, s)
	case layout.History:
		return weeklyHistoryWidget(s)
	case layout.Credits:
		return creditsWidget(s)
	}
	return WidgetData{}
}

func activityWidget(s usage.Snapshot, work activity.Overview) WidgetData {
	if !work.Loaded {
		return WidgetData{Empty: "Reading agent activity"}
	}
	var working, waiting, unfinished int
	data := WidgetData{}
	for _, session := range report.WorkRows(s, work, s.Now) {
		if session.State == activity.LiveWaiting {
			waiting++
		} else if session.State == activity.LiveWorking {
			working++
		} else {
			continue
		}
		if len(data.Rows) < widgetRowLimit {
			data.Rows = append(data.Rows, WidgetRow{Work: &WidgetWork{Project: report.ProjectName(session.Project), State: string(session.State), Since: session.Since}, Target: widgetTarget(dimWork, session.Harness+workSeparator+session.Session), Label: report.HarnessName(s, session.Harness), Detail: string(session.State) + " · " + report.ProjectName(session.Project)})
		}
	}
	for _, run := range work.Runs {
		if run.State == activity.RunCompleted || run.Old {
			continue
		}
		unfinished++
		if len(data.Rows) < widgetRowLimit {
			data.Rows = append(data.Rows, WidgetRow{Work: &WidgetWork{Task: report.Clean(run.Task), State: string(run.State), Since: run.Updated}, Target: widgetTarget(dimRun, run.ID), Label: report.ProjectName(run.Project), Detail: string(run.State)})
		}
	}
	data.Metrics = []WidgetMetric{{"Working", float64(working), unitCount}, {"Waiting for input", float64(waiting), unitCount}, {"Unfinished runs", float64(unfinished), unitCount}}
	if len(work.Hooks) == 0 && working == 0 && waiting == 0 {
		data.Empty = "Set up session hooks with ax help hooks"
	}
	return data
}

func spendWidget(s usage.Snapshot) WidgetData {
	stats := s.Stats
	haveSpend := s.Spend != (usage.Spend{})
	if stats.Total.Requests == 0 && !haveSpend {
		return WidgetData{Empty: "No spend in this period"}
	}
	data := WidgetData{}
	paidLabel := "Estimated paid"
	if s.Spend.Unknown > 0 {
		paidLabel = "Known charges"
	}
	usageLabel := "Usage at API prices"
	if stats.UnpricedTokens > 0 {
		usageLabel = "Priced usage value"
		data.Empty = report.Tokens(stats.UnpricedTokens) + " tokens have no price"
		if stats.UnpricedTokens >= stats.Total.Tokens() && stats.Total.Cost == 0 {
			if haveSpend {
				data.Metrics = []WidgetMetric{{paidLabel, s.Spend.Paid(), unitMoney}}
			}
			return data
		}
	}
	data.Metrics = []WidgetMetric{
		{paidLabel, s.Spend.Paid(), unitMoney},
		{"Subscription usage value", s.Spend.SubscriptionValue, unitMoney},
		{usageLabel, stats.Total.Cost, unitMoney},
	}
	if s.Spend.Unknown > 0 {
		if data.Empty != "" {
			data.Empty += " · "
		}
		data.Empty += report.Money(s.Spend.Unknown) + " of usage has unknown billing"
	}
	return data
}

func usageWidget(stats usage.Stats) WidgetData {
	if stats.Total.Requests == 0 {
		return WidgetData{Empty: "No recorded usage in this period. Try widening the range or run ax usage setup."}
	}
	total := stats.Total
	return WidgetData{Metrics: []WidgetMetric{
		{"Tokens", float64(total.Tokens()), unitTokens},
		{"Requests", float64(total.Requests), unitCount},
		{"Sessions", float64(stats.SessionCount), unitCount},
		{"Cache hit", total.CacheHit() * 100, unitPercent},
	}, Rows: []WidgetRow{
		{Label: "Input", Value: float64(total.Input), Unit: unitTokens},
		{Label: "Output", Value: float64(total.Output), Unit: unitTokens},
		{Label: "Cache read", Value: float64(total.CacheRead), Unit: unitTokens},
		{Label: "Cache write", Value: float64(total.CacheWrite), Unit: unitTokens},
	}}
}

func trendWidget(stats usage.Stats) WidgetData {
	if len(stats.Series) == 0 || stats.Total.Requests == 0 {
		return WidgetData{Empty: "No usage trend in this period"}
	}
	series := stats.Series
	data := WidgetData{SeriesUnit: unitMoney, SeriesLabel: stats.SeriesLabel}
	if stats.Total.UnpricedRequests > 0 {
		if stats.Total.Requests == stats.Total.UnpricedRequests {
			return WidgetData{Empty: "No prices for these requests"}
		}
		data.Empty = "Only requests with a price are included."
	}
	if stats.SeriesWidth > 0 && !stats.SeriesStart.IsZero() {
		data.FirstBucket, data.BucketMillis = stats.SeriesStart.UnixMilli(), stats.SeriesWidth.Milliseconds()
		count := min(len(series), max(0, int(stats.Now.Sub(stats.SeriesStart)/stats.SeriesWidth)+1))
		series = series[:count]
		end := stats.SeriesStart.Add(time.Duration(count) * stats.SeriesWidth)
		if end.After(stats.Now) {
			end = stats.Now
		}
		date := "Jan 2 15:04"
		if end.Sub(stats.SeriesStart) < 24*time.Hour {
			date = "15:04"
		}
		data.SeriesStart, data.SeriesEnd = stats.SeriesStart.Format(date), end.Format(date)
	}
	data.Series = slices.Clone(series)
	if change, ok := stats.Change(); ok {
		data.Metrics = []WidgetMetric{{"Change from previous period", change * 100, unitPercent}}
	}
	return data
}

func pulseWidget(stats usage.Stats) WidgetData {
	series := make([]float64, len(stats.Minutes))
	var total int64
	for i, tokens := range stats.Minutes {
		total += tokens
		series[i] = float64(tokens)
	}
	if total == 0 {
		return WidgetData{Empty: "No recorded token activity in the last hour"}
	}
	return WidgetData{Metrics: []WidgetMetric{
		{"Burn rate", stats.Burn, unitBurn},
		{"Token rate", stats.Rate, unitRate},
		{"Recently active sessions", float64(stats.Active), unitCount},
	}, Series: series, SeriesLabel: "Last 60 minutes", SeriesUnit: unitTokens, FirstBucket: stats.Now.Add(-time.Hour).UnixMilli(), BucketMillis: time.Minute.Milliseconds(), SeriesStart: stats.Now.Add(-time.Hour).Format("15:04"), SeriesEnd: stats.Now.Format("15:04")}
}

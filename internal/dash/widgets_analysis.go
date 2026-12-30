package dash

import (
	"cmp"
	"slices"

	"agenttricks/internal/dash/layout"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func tokens(label string, value int64) WidgetMetric {
	return WidgetMetric{label, float64(value), unitTokens}
}

func share(part, total int64) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(part) / float64(total)
}

func modelAnalysisWidget(id WidgetID, stats usage.Stats) WidgetData {
	t := stats.Total
	if t.Requests == 0 {
		return WidgetData{Empty: "No requests in the selected period"}
	}
	data := WidgetData{}
	switch id {
	case layout.Cache:
		data.Metrics = []WidgetMetric{{"Prompt cache hit", t.CacheHit() * 100, unitPercent}, tokens("Cache reads", t.CacheRead), tokens("Cache writes", t.CacheWrite)}
	case layout.Context:
		data.Metrics = []WidgetMetric{tokens("Peak prompt", t.MaxContext), tokens("Mean prompt", t.MeanContext()), {"Requests", float64(t.Requests), unitCount}}
	case layout.Reasoning:
		if t.Reasoning == 0 {
			return WidgetData{Empty: "No separate reasoning counts in these logs"}
		}
		data.Metrics = []WidgetMetric{tokens("Reasoning", t.Reasoning), {"Share of output", share(t.Reasoning, t.Output), unitPercent}, tokens("Total output", t.Output)}
	case layout.Delegation:
		data.Metrics = []WidgetMetric{{"Child requests", float64(t.SubagentRequests), unitCount}, {"Share of requests", share(int64(t.SubagentRequests), int64(t.Requests)), unitPercent}, {"Child usage value", t.SubagentCost, unitMoney}}
	case layout.UnitCost:
		if t.UnpricedRequests == 0 && stats.UnpricedTokens == 0 {
			data.Metrics = []WidgetMetric{{"Mean per request", t.CostPerRequest(), unitMoney}}
		} else {
			data.Empty = report.Tokens(stats.UnpricedTokens) + " unpriced tokens · costs are partial"
		}
	case layout.Coverage:
		priced := max(t.Tokens()-stats.UnpricedTokens, 0)
		data.Metrics = []WidgetMetric{{"Tokens with a price", share(priced, t.Tokens()), unitPercent}, tokens("Priced", priced), tokens("Unpriced", stats.UnpricedTokens)}
	}
	for name, row := range stats.Models {
		item, ok := modelAnalysisRow(id, name, row)
		if ok {
			data.Rows = append(data.Rows, item)
		}
	}
	data.Rows = rankedRows(data.Rows)
	return data
}

func modelAnalysisRow(id WidgetID, name string, r usage.Row) (WidgetRow, bool) {
	row := WidgetRow{Target: widgetTarget(usage.DimModel, name), Label: name}
	requests := report.Count(r.Requests) + " " + report.Plural(r.Requests, "request")
	switch id {
	case layout.Cache:
		row.Value, row.Unit = r.CacheHit()*100, unitPercent
		row.Detail = report.Tokens(r.CacheRead) + " read · " + report.Tokens(r.CacheWrite) + " written"
	case layout.Context:
		row.Value, row.Unit = float64(r.MaxContext), unitTokens
		row.Detail = "Mean " + report.Tokens(r.MeanContext()) + " · " + requests
	case layout.Reasoning:
		if r.Reasoning == 0 {
			return row, false
		}
		row.Value, row.Unit = float64(r.Reasoning), unitTokens
		row.Detail = report.Percent(share(r.Reasoning, r.Output)/100) + " of output"
	case layout.Delegation:
		if r.SubagentRequests == 0 {
			return row, false
		}
		row.Value, row.Unit = float64(r.SubagentRequests), unitCount
		row.Detail = report.Money(r.SubagentCost) + " child usage value · " + requests + " total"
	case layout.UnitCost:
		if r.Priced == usage.PricedNone || r.Requests <= r.UnpricedRequests {
			return row, false
		}
		priced := r.Requests - r.UnpricedRequests
		row.Value, row.Unit, row.Detail = r.CostPerRequest(), unitMoney, requests+" · "+report.Money(r.Cost)+" usage value"
		if r.UnpricedRequests > 0 {
			row.Detail = report.Count(priced) + " of " + requests + " priced"
		}
	case layout.Coverage:
		row.Value, row.Unit, row.Detail = float64(r.Tokens()), unitTokens, string(r.Priced)+" · "+requests
		if r.UnpricedRequests > 0 {
			row.Detail += " · " + report.Count(r.UnpricedRequests) + " unpriced"
		}
	}
	return row, true
}

func rankedRows(rows []WidgetRow) []WidgetRow {
	slices.SortFunc(rows, func(a, b WidgetRow) int {
		return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(a.Label, b.Label), cmp.Compare(a.Detail, b.Detail))
	})
	return rows[:min(len(rows), widgetRowLimit)]
}

func surfacesWidget(s usage.Snapshot) WidgetData {
	if len(s.Stats.Harnesses) == 0 {
		return WidgetData{Empty: "No harness activity in the selected period"}
	}
	data := WidgetData{}
	for key, r := range s.Stats.Harnesses {
		data.Rows = append(data.Rows, WidgetRow{Label: report.HarnessName(s, key.Harness) + " · " + string(key.Surface), Detail: report.Tokens(r.Tokens()) + " tokens · " + report.RowCost(r, true) + " usage value", Value: float64(r.Requests), Unit: report.Plural(r.Requests, "request")})
	}
	data.Rows = rankedRows(data.Rows)
	return data
}

func intensityWidget(s usage.Snapshot) WidgetData {
	stats := s.Stats
	if stats.SessionCount == 0 {
		return WidgetData{Empty: "No sessions in the selected period"}
	}
	data := WidgetData{Metrics: []WidgetMetric{{"Sessions", float64(stats.SessionCount), unitCount}, {"Requests per session", float64(stats.Total.Requests) / float64(stats.SessionCount), "requests/session"}}}
	for _, r := range stats.Sessions {
		detail := report.HarnessName(s, r.Harness) + " · " + r.Model
		if r.ID != "" {
			detail += " · " + report.ShortID(report.SessionID(r.ID))
		}
		if !r.First.IsZero() && r.Last.After(r.First) {
			detail += " · " + report.Span(r.Last.Sub(r.First)) + " span"
		}
		data.Rows = append(data.Rows, WidgetRow{Target: widgetTarget(usage.DimSession, sessionValue(r)), Label: report.ProjectName(r.Project), Detail: detail, Value: float64(r.Requests), Unit: report.Plural(r.Requests, "request")})
	}
	data.Rows = rankedRows(data.Rows)
	return data
}

func velocityWidget(stats usage.Stats) WidgetData {
	data := pulseWidget(stats)
	if len(data.Series) == 0 {
		return data
	}
	var last5, last15, last60 float64
	for i, n := range data.Series {
		last60 += n
		if i >= 45 {
			last15 += n
		}
		if i >= 55 {
			last5 += n
		}
	}
	data.Metrics = []WidgetMetric{{"Last 5 min", last5 / 5, unitRate}, {"Last 15 min", last15 / 15, unitRate}, {"Last 60 min", last60 / 60, unitRate}}
	data.SeriesLabel = "Tokens per minute · last hour"
	return data
}

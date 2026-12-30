package dash

import (
	"strings"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

func modelProviders(s usage.Stats, model string) string {
	names := s.ModelProviders(model)
	for i, id := range names {
		names[i] = report.ProviderName(id)
	}
	return strings.Join(names, ", ")
}

// modelsGrid is the models with cost per request, cache hit, the share of
// output spent on reasoning, and the largest and mean prompt.
func modelsGrid(s usage.Snapshot, unicode bool) grid {
	g := grid{columns: []report.Column{{Title: "model"}, {Title: "provider"}, {Title: "tokens", Right: true}, {Title: "requests", Right: true},
		{Title: "cost", Right: true}, {Title: "per request", Right: true}, {Title: "cache hit", Right: true},
		{Title: "reasoning", Right: true}, {Title: "max context", Right: true}, {Title: "mean context", Right: true}}}
	for _, name := range report.SortedModels(s.Stats) {
		row := s.Stats.Models[name]
		if !s.Filter.KeepRow(row) {
			continue
		}
		reasoning := 0.0
		if row.Output > 0 {
			reasoning = float64(row.Reasoning) / float64(row.Output)
		}
		g.rows = append(g.rows, rowOf(drill{usage.DimModel, name}, []report.Parts{
			report.P(report.ToneStrong, name), report.P(report.ToneNormal, modelProviders(s.Stats, name)),
			report.P(report.ToneNormal, report.Tokens(row.Tokens())), report.P(report.ToneNormal, report.Count(row.Requests)),
			report.P(report.ToneStrong, report.RowCost(row, unicode)), report.P(report.ToneNormal, report.CostCell(row.Priced, row.CostPerRequest(), unicode)),
			report.P(report.ToneNormal, report.Percent(row.CacheHit())), report.P(report.ToneNormal, report.Percent(reasoning)),
			report.P(report.ToneNormal, report.Tokens(row.MaxContext)), report.P(report.ToneNormal, report.Tokens(row.MeanContext())),
		}, map[int]float64{2: float64(row.Tokens()), 3: float64(row.Requests), 4: row.Cost, 5: row.CostPerRequest(),
			6: row.CacheHit(), 7: reasoning, 8: float64(row.MaxContext), 9: float64(row.MeanContext())}))
	}
	return g
}

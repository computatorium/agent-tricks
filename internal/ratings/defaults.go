package ratings

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"agenttricks/internal/catalog"
)

// workerCostBound limits measured task cost for worker roles relative to the cheapest family.
const workerCostBound = 2.0

// effortTolerance is how many points below its best measured score an effort
// may fall and still qualify for selection. The lowest qualifying effort wins.
const effortTolerance = 1.0

func init() { catalog.SetDefaultSource(evidenceDefault) }

var defaultScores = sync.OnceValue(func() []Score {
	rows, err := Read("")
	if err != nil {
		return nil
	}
	return rows
})

func evidenceDefault(provider, role string, families []string) (catalog.RoleDefault, bool) {
	return roleDefaultFrom(defaultScores(), provider, role, families)
}

func isWorkerRole(role string) bool {
	switch role {
	case "builder", "fixer", "researcher", "coordinator":
		return true
	}
	return false
}

type familyEvidence struct {
	family string
	best   float64
	cost   *float64
	scores []Score // measurements on the metric, for the effort choice
}

// roleDefaultFrom is the pure ranking over a score set.
func roleDefaultFrom(scores []Score, provider, role string, families []string) (catalog.RoleDefault, bool) {
	basis, ok := workflowEvidence(role)
	if !ok || len(families) == 0 {
		return catalog.RoleDefault{}, false
	}
	metric := basis.Metric
	ranked := rankFamilies(scores, provider, metric, families)
	var alternative string
	switch metric {
	case codingIndex:
		alternative = "Epoch SWE-bench Verified"
	case "Terminal-Bench-Science 0.1":
		alternative = "Epoch GPQA Diamond"
	}
	if alternative != "" {
		updated := rankFamilies(scores, provider, alternative, families)
		if len(updated) >= 2 && (len(ranked) < 2 || comparisonDate(updated) > comparisonDate(ranked)) {
			metric, ranked = alternative, updated
		}
	}
	if len(ranked) < 2 && metric != generalIndex {
		metric = generalIndex
		ranked = rankFamilies(scores, provider, metric, families)
	}
	if len(ranked) < 2 {
		return catalog.RoleDefault{}, false
	}
	if isWorkerRole(role) {
		ranked = withinCostBound(ranked)
	}
	best := ranked[0]
	source := "from evidence: " + metric
	d := catalog.RoleDefault{Family: best.family, FamilyBasis: source}
	if effort, ok := cheapestEffort(best.scores); ok {
		d.Effort, d.EffortBasis = effort, source
	}
	return d, true
}

// comparisonDate is the second newest of the families’ latest measurement dates.
func comparisonDate(ranked []familyEvidence) string {
	var first, second string
	for _, family := range ranked {
		var latest string
		for _, row := range family.scores {
			date := row.RunDate
			if date == "" {
				date = row.Date
			}
			latest = max(latest, date)
		}
		if latest >= first {
			first, second = latest, first
		} else {
			second = max(second, latest)
		}
	}
	return second
}

func rankFamilies(scores []Score, provider, metric string, families []string) []familyEvidence {
	byFamily := map[string]*familyEvidence{}
	for _, s := range scores {
		if s.Metric != metric || !strings.EqualFold(s.Provider, provider) {
			continue
		}
		family := scoreFamily(provider, s)
		if !slices.Contains(families, family) {
			continue
		}
		e := byFamily[family]
		if e == nil {
			e = &familyEvidence{family: family, best: s.Score, cost: s.CostUSD}
			byFamily[family] = e
		}
		e.scores = append(e.scores, s)
		if s.Score > e.best || s.Score == e.best && cheaper(s.CostUSD, e.cost) {
			e.best, e.cost = s.Score, s.CostUSD
		}
	}
	ranked := make([]familyEvidence, 0, len(byFamily))
	for _, e := range byFamily {
		ranked = append(ranked, *e)
	}
	slices.SortFunc(ranked, func(a, b familyEvidence) int {
		return cmp.Or(cmp.Compare(b.best, a.best), compareCost(a.cost, b.cost), cmp.Compare(a.family, b.family))
	})
	return ranked
}

func cheaper(a, b *float64) bool { return compareCost(a, b) < 0 }

// compareCost orders a known cost before an unknown one.
func compareCost(a, b *float64) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(*a, *b)
}

// withinCostBound drops families whose measured cost is far above the cheapest
// measured one; a family with no measured cost is not bounded out.
func withinCostBound(ranked []familyEvidence) []familyEvidence {
	var floor *float64
	for _, e := range ranked {
		if e.cost != nil && (floor == nil || *e.cost < *floor) {
			floor = e.cost
		}
	}
	if floor == nil {
		return ranked
	}
	kept := make([]familyEvidence, 0, len(ranked))
	for _, e := range ranked {
		if e.cost == nil || *e.cost <= *floor*workerCostBound {
			kept = append(kept, e)
		}
	}
	return kept
}

// scoreFamily maps a measurement to the catalog family it measures: through
// the exact model version, then the model's label written as an ID, then the
// score's own family name or its last dash-separated part.
func scoreFamily(provider string, s Score) string {
	if s.ModelVersion != "" {
		if f := catalog.FamilyOf(provider, s.ModelVersion); f != "" {
			return f
		}
	}
	if f := catalog.FamilyOf(provider, labelID(s.Model)); f != "" {
		return f
	}
	if f := catalog.FamilyOf(provider, strings.ToLower(s.Family)); f != "" {
		return f
	}
	return strings.ToLower(s.Family)
}

// labelID writes a model label as a model ID ("DeepSeek V4.1 Flash 1017" as
// "deepseek-v4.1-flash-1017").
func labelID(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), "-"))
}

// portableEffort reads the tested effort of a measurement ("max, default
// fallback", "high") as a portable effort. Max is the top level.
func portableEffort(tested string) (catalog.Effort, bool) {
	first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tested)), ",")
	if strings.TrimSpace(first) == "max" {
		return catalog.EffortXHigh, true
	}
	e, err := catalog.ParseEffort(first)
	return e, err == nil
}

// cheapestEffort is the lowest effort whose best score is within
// effortTolerance of the model's best. It needs at least two distinct measured
// efforts; one measurement says nothing about what a lower effort would do.
func cheapestEffort(scores []Score) (catalog.Effort, bool) {
	best := map[catalog.Effort]float64{}
	for _, s := range scores {
		e, ok := portableEffort(s.Effort)
		if !ok {
			continue
		}
		if prior, seen := best[e]; !seen || s.Score > prior {
			best[e] = s.Score
		}
	}
	if len(best) < 2 {
		return "", false
	}
	var top float64
	for _, v := range best {
		top = max(top, v)
	}
	for _, e := range catalog.Efforts() {
		if v, ok := best[e]; ok && v >= top-effortTolerance {
			return e, true
		}
	}
	return "", false
}

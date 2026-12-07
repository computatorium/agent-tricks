package plan

import (
	"math"
	"sort"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

const (
	week           = 7 * 24 * time.Hour
	measureDays    = 120 // how far back weeks are used to measure an allowance
	measureMinUsed = 10  // percent of a week that must be used before it says anything about the allowance
)

// group is the samples of one limit window.
type group struct {
	plan    string // lower case; "" when the sample did not say
	minutes int
	resets  time.Time
	peak    float64 // the highest percentage seen
	at      time.Time
}

// windowKey tells one window from the next by its reset time, which moves by
// seconds between records.
type windowKey struct {
	minutes int
	hour    int64
}

func keyOf(minutes int, resets time.Time) windowKey {
	return windowKey{minutes, int64(math.Round(float64(resets.Unix()) / 3600))}
}

// groups gathers limit records into the windows they describe, in order of
// first sight. minutes selects one window length; 0 keeps all.
func groups(samples []usage.LimitSample, minutes int) []group {
	var out []group
	index := map[windowKey]int{}
	for _, s := range samples {
		if minutes != 0 && s.Minutes != minutes {
			continue
		}
		if !strings.EqualFold(sampleLabel(s), windowLabel(s.Minutes)) {
			continue // plan-wide comparisons do not use a model's private cap
		}
		key := keyOf(s.Minutes, s.Resets)
		i, found := index[key]
		if !found {
			i = len(out)
			index[key] = i
			out = append(out, group{plan: strings.ToLower(s.Plan), minutes: s.Minutes, resets: s.Resets, peak: -1, at: s.Time})
		}
		if s.UsedPercent > out[i].peak {
			out[i].peak, out[i].at, out[i].plan = s.UsedPercent, s.Time, strings.ToLower(s.Plan)
		}
	}
	return out
}

// measurement is what a full week of one plan's allowance is worth.
type measurement struct {
	value float64 // dollars of API-priced usage
	weeks int
}

// measure works out, for each plan, the API-priced usage in a full week of its
// allowance (median over the weeks measured). A week says something only if a
// fair share of it was used. Usage not logged on this computer (another
// device, the web) still moved the limit, so the true figure can only be higher.
func measure(weekly []group, c *costs, now time.Time) map[string]measurement {
	ratios := map[string][]float64{}
	for _, g := range weekly {
		if g.peak < measureMinUsed || g.at.Before(now.AddDate(0, 0, -measureDays)) {
			continue
		}
		if cost := c.between(g.resets.Add(-week), g.at); cost > 0 {
			ratios[g.plan] = append(ratios[g.plan], cost/g.peak*100)
		}
	}
	out := make(map[string]measurement, len(ratios))
	for plan, list := range ratios {
		out[plan] = measurement{median(list), len(list)}
	}
	return out
}

func median(values []float64) float64 {
	sort.Float64s(values)
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return values[middle]
	}
	return (values[middle-1] + values[middle]) / 2
}

// samePlan compares plan names as the harness and the provider each write them;
// a sample or account that names no plan matches any.
func samePlan(a, b string) bool { return a == "" || b == "" || strings.EqualFold(a, b) }

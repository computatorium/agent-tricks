package plan

import (
	"math"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

const (
	resetJitter   = 2 * time.Minute // some sources round the scheduled reset
	learningDays  = 35
	maxIdleSample = 12 * time.Hour
)

type interval struct {
	end   time.Time
	reset time.Time
	span  time.Duration
	rate  float64 // fraction of the limit per hour
}

type rateEstimate struct {
	mean, deviation        float64
	count, current, cycles int
	currentCoverage        time.Duration
}

type windowScope struct {
	label   string
	minutes int
}

func scopeOf(label string, minutes int) windowScope {
	return windowScope{strings.ToLower(strings.TrimSpace(label)), minutes}
}

func projectWindows(p *usage.Plan, account usage.Account, samples []usage.LimitSample, resets []usage.GiftedReset, now time.Time) {
	scoped := map[windowScope][]usage.LimitSample{}
	for _, sample := range samples {
		if !samePlan(sample.Plan, account.Plan) || sample.Time.Before(now.AddDate(0, 0, -learningDays)) ||
			!sample.Resets.After(sample.Time) || sample.UsedPercent < 0 || sample.UsedPercent > 100 || math.IsNaN(sample.UsedPercent) {
			continue
		}
		key := scopeOf(sampleLabel(sample), sample.Minutes)
		list := scoped[key]
		if len(list) != 0 && list[len(list)-1].Time.Equal(sample.Time) {
			list = list[:len(list)-1] // one provider/log observation per instant
		}
		scoped[key] = append(list, sample)
	}
	for i := range p.Windows {
		w := &p.Windows[i]
		key := scopeOf(w.Label, w.Minutes)
		list := scoped[key]
		markers := resetsFor(resets, account.Key, w.Label, now)
		if len(markers) > 0 {
			w.LastGiftedReset = &markers[len(markers)-1]
		}
		seen := account.Reading.Seen
		if account.Reading.State == usage.ReadingLocal && len(list) > 0 && sameCycle(w.Resets, list[len(list)-1].Resets) {
			seen = list[len(list)-1].Time
		}
		w.ObservedAt = seen
		if at := w.LastGiftedReset; at != nil && !at.Before(seen) && (w.Resets.IsZero() || at.Before(w.Resets)) {
			w.GiftedReset = at
			w.Used, w.Resets, w.HasPace, w.RunsOut = 0, time.Time{}, false, time.Time{}
			continue
		}
		if w.Label == usage.LabelWeekly {
			pace(w, seen, now)
		}
		currentEvidence := len(list) > 1 && slices.ContainsFunc(list[:len(list)-1], func(s usage.LimitSample) bool {
			return sameCycle(s.Resets, w.Resets)
		})
		if w.Resets.After(now) && len(list) > 1 && math.Abs(w.Used*hundredPct-list[len(list)-1].UsedPercent) < 1e-9 {
			w.Exhaustion = estimateLimit(w, list, markers, now)
		}
		if w.Exhaustion != nil {
			w.Pace, w.HasPace, w.RunsOut = w.Exhaustion.ProjectedUsed, true, time.Time{}
			if w.Exhaustion.ExhaustsAt != nil {
				w.RunsOut = *w.Exhaustion.ExhaustsAt
			}
		} else if currentEvidence || seen.IsZero() || seen.After(now) || now.Sub(seen) > freshness(w.Minutes) ||
			!w.RunsOut.IsZero() && !w.RunsOut.After(now) {
			w.HasPace, w.RunsOut = false, time.Time{}
		}
	}
}

func resetsFor(resets []usage.GiftedReset, account, label string, now time.Time) []time.Time {
	var found []time.Time
	for _, reset := range resets {
		if reset.Account == account && strings.EqualFold(reset.Window, label) && !reset.At.After(now) {
			found = append(found, reset.At)
		}
	}
	slices.SortFunc(found, time.Time.Compare)
	return found
}

func sameCycle(a, b time.Time) bool { return a.Sub(b).Abs() <= resetJitter }

func freshness(minutes int) time.Duration {
	if minutes > 0 && minutes <= usage.WeekMinutes {
		return min(maxIdleSample, max(15*time.Minute, time.Duration(minutes)*time.Minute/8))
	}
	return maxIdleSample
}

func estimateLimit(w *usage.Window, samples []usage.LimitSample, markers []time.Time, now time.Time) *usage.ExhaustionForecast {
	anchor := samples[len(samples)-1]
	horizon := freshness(w.Minutes)
	if now.Sub(anchor.Time) > horizon || !sameCycle(w.Resets, anchor.Resets) || anchor.UsedPercent >= 100 {
		return nil
	}
	history := learnIntervals(samples, markers, horizon)
	estimate := weightedRate(history, anchor, now, horizon, w.Minutes == usage.WeekMinutes)
	rate := estimate.mean
	afterGift := len(markers) > 0 && !markers[len(markers)-1].Before(anchor.Time.Add(-horizon))
	if estimate.count == 0 || estimate.current == 0 && (estimate.cycles < 3 || afterGift) {
		return nil
	}
	confidence := usage.ForecastLow
	if estimate.count >= 3 && estimate.current >= 2 && estimate.currentCoverage >= min(horizon/4, 30*time.Minute) &&
		estimate.deviation <= max(rate, 0.01) && now.Sub(anchor.Time) <= horizon/2 {
		confidence = usage.ForecastMedium
		if estimate.count >= 6 && estimate.cycles >= 2 && estimate.currentCoverage >= min(horizon/2, time.Hour) &&
			estimate.deviation <= max(rate*0.5, 0.005) {
			confidence = usage.ForecastHigh
		}
	}
	left := 1 - anchor.UsedPercent/hundredPct
	forecast := &usage.ExhaustionForecast{
		ProjectedUsed: anchor.UsedPercent/hundredPct + rate*w.Resets.Sub(anchor.Time).Hours(),
		Confidence:    confidence, Samples: estimate.count, Basis: usage.ForecastObserved, ObservedAt: anchor.Time,
	}
	if rate > 0 && left/rate < w.Resets.Sub(anchor.Time).Hours() {
		at := anchor.Time.Add(time.Duration(left / rate * float64(time.Hour)))
		if !at.After(now) {
			return nil // the next observation must resolve a predicted crossing in the past
		}
		forecast.ExhaustsAt = &at
	}
	return forecast
}

// learnIntervals treats a falling counter or a gifted reset as a new baseline
// even when the provider leaves the scheduled reset time in place.
func learnIntervals(samples []usage.LimitSample, markers []time.Time, horizon time.Duration) []interval {
	var learned []interval
	marker := 0
	baseline := samples[0]
	for i := 1; i < len(samples); i++ {
		previous, next := samples[i-1], samples[i]
		for marker < len(markers) && markers[marker].Before(previous.Time) {
			marker++
		}
		switch {
		case !sameCycle(baseline.Resets, next.Resets), !baseline.Resets.After(next.Time), !samePlan(baseline.Plan, next.Plan), !samePlan(previous.Plan, next.Plan):
			baseline = next
			continue
		case next.UsedPercent < previous.UsedPercent, marker < len(markers) && !markers[marker].After(next.Time):
			for len(learned) > 0 && sameCycle(learned[len(learned)-1].reset, next.Resets) {
				learned = learned[:len(learned)-1]
			}
			baseline = next
			continue
		}
		elapsed := next.Time.Sub(baseline.Time)
		if elapsed < time.Minute {
			continue
		}
		if elapsed <= 4*horizon && baseline.UsedPercent < 100 {
			learned = append(learned, interval{next.Time, next.Resets, elapsed, (next.UsedPercent - baseline.UsedPercent) / hundredPct / elapsed.Hours()})
		}
		baseline = next
	}
	return learned
}

// weightedRate emphasizes recent changes in the current cycle and uses past
// cycles most when they ended their observation interval at a similar hour.
func weightedRate(history []interval, anchor usage.LimitSample, now time.Time, horizon time.Duration, weekly bool) rateEstimate {
	type moment struct{ weight, rate, square float64 }
	var past, present moment
	var estimate rateEstimate
	var previousCycle time.Time
	for _, row := range history {
		age := now.Sub(row.end)
		ownCycle := sameCycle(row.reset, anchor.Resets)
		selected := &past
		var weight float64
		if ownCycle {
			covered := min(row.span, 4*horizon-age)
			if covered <= 0 {
				continue
			}
			weight = exposedHours(age, covered, horizon)
			selected = &present
			estimate.current++
			estimate.currentCoverage += covered
		} else {
			local := row.end.Add(-row.span / 2).In(now.Location())
			hours := math.Abs(float64(local.Hour() - now.Hour()))
			weight = exposedHours(age, row.span, week) * math.Exp2(-min(hours, 24-hours)/3)
			if weekly && local.Weekday() != now.Weekday() {
				weight /= 2
			}
		}
		if !sameCycle(previousCycle, row.reset) {
			estimate.cycles++
			previousCycle = row.reset
		}
		selected.weight += weight
		selected.rate += weight * row.rate
		selected.square += weight * row.rate * row.rate
		estimate.count++
	}
	if past.weight > 0 && present.weight > 0 {
		// A busy historical cycle cannot drown out the account's current pace.
		scale := min(1, 0.35*present.weight/past.weight)
		past.weight, past.rate, past.square = past.weight*scale, past.rate*scale, past.square*scale
	}
	if weight := past.weight + present.weight; weight > 0 {
		estimate.mean = (past.rate + present.rate) / weight
		estimate.deviation = math.Sqrt(max(0, (past.square+present.square)/weight-estimate.mean*estimate.mean))
	}
	return estimate
}

// exposedHours integrates the decay over the entire observed interval, so
// splitting the very same burn into more readings does not increase its weight.
func exposedHours(age, span, halfLife time.Duration) float64 {
	decay := math.Ln2 / halfLife.Hours()
	return math.Exp(-age.Hours()*decay) * -math.Expm1(-span.Hours()*decay) / decay
}

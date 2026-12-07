package plan

import (
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func TestAdaptiveExhaustionFollowsWindowObservations(t *testing.T) {
	reset := now.Add(4 * time.Hour)
	reading := codexAccount(usage.ReadingLive)
	reading.Reading.Seen = now
	reading.Reading.Windows = []usage.Window{
		{Label: usage.LabelFiveHour, Minutes: usage.SessionMinutes, Used: 0.4, Resets: reset},
		{Label: "model-only", Minutes: usage.SessionMinutes, Used: 0.6, Resets: reset},
	}
	input := usage.PlanInput{Accounts: []usage.Account{reading}, Now: now}
	sample := func(at time.Time, percent float64, label string) usage.LimitSample {
		return usage.LimitSample{Account: reading.Key, Provider: reading.Provider, Time: at,
			Minutes: usage.SessionMinutes, Label: label, UsedPercent: percent, Resets: reset}
	}
	input.Samples = []usage.LimitSample{
		sample(now.Add(-time.Hour), 20, usage.LabelFiveHour),
		sample(now.Add(-time.Hour), 60, "model-only"),
	}
	windows := Build(input)[0].Windows
	fast, idle := windows[0].Exhaustion, windows[1].Exhaustion
	if fast == nil || fast.ExhaustsAt == nil || fast.ExhaustsAt.Sub(now.Add(3*time.Hour)).Abs() > time.Second ||
		!near(fast.ProjectedUsed, 1.2) || fast.Samples != 1 || fast.Confidence != usage.ForecastLow {
		t.Fatalf("fast forecast %+v", fast)
	}
	if idle == nil || idle.ExhaustsAt != nil || !near(idle.ProjectedUsed, 0.6) {
		t.Fatalf("idle forecast %+v", idle)
	}
	input.Samples = append(input.Samples, sample(now.Add(-30*time.Minute), 40, usage.LabelFiveHour))
	slower := Build(input)[0].Windows[0].Exhaustion
	if slower == nil || slower.ProjectedUsed >= fast.ProjectedUsed || slower.Samples != 2 {
		t.Fatalf("forecast should fall when recent use flattens: %+v", slower)
	}
}

func TestAdaptiveExhaustionSuppressesOldOrInconsistentEvidence(t *testing.T) {
	for _, scenario := range []struct {
		name              string
		age               time.Duration
		anchor, displayed float64
	}{
		{"reading is stale", time.Hour, 0.6, 0.6},
		{"crossing was already predicted in the past", 10 * time.Minute, 0.99, 0.99},
		{"newer sample conflicts with displayed live reading", 0, 0.8, 0.7},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a := codexAccount(usage.ReadingLive)
			a.Reading.Seen = now.Add(-scenario.age - time.Minute)
			reset := now.Add(time.Hour)
			a.Reading.Windows = []usage.Window{{Label: usage.LabelFiveHour, Minutes: usage.SessionMinutes, Used: scenario.displayed, Resets: reset}}
			anchor := usage.LimitSample{Account: a.Key, Minutes: usage.SessionMinutes, Resets: reset, Time: now.Add(-scenario.age), UsedPercent: scenario.anchor * 100}
			previous := anchor
			previous.Time, previous.UsedPercent = previous.Time.Add(-20*time.Minute), previous.UsedPercent-20
			w := Build(usage.PlanInput{Now: now, Accounts: []usage.Account{a}, Samples: []usage.LimitSample{anchor, previous}})[0].Windows[0]
			if w.Exhaustion != nil || !w.RunsOut.IsZero() {
				t.Fatalf("unexpected projection %+v", w)
			}
		})
	}
}

func TestGiftedResetOnlyAffectsItsAccountAndWindow(t *testing.T) {
	a := codexAccount(usage.ReadingLive)
	reset := now.Add(2 * time.Hour)
	a.Reading.Seen = now.Add(-20 * time.Minute)
	a.Reading.Windows = []usage.Window{
		{Label: usage.LabelFiveHour, Minutes: usage.SessionMinutes, Used: 0.8, Resets: reset},
		{Label: usage.LabelWeekly, Minutes: usage.WeekMinutes, Used: 0.8, Resets: reset},
	}
	b := a
	b.Key = "openai/other"
	marker := usage.GiftedReset{Account: a.Key, Window: usage.LabelFiveHour, At: now.Add(-10 * time.Minute)}
	in := usage.PlanInput{Now: now, Accounts: []usage.Account{a, b}, GiftedResets: []usage.GiftedReset{marker}}
	plans := Build(in)
	first := plans[0].Windows[0]
	if first.GiftedReset == nil || !first.GiftedReset.Equal(marker.At) || first.Exhaustion != nil ||
		first.Used != 0 || !first.Resets.IsZero() || first.HasPace {
		t.Fatalf("window after gift %+v", first)
	}
	for _, unaffected := range []usage.Window{plans[0].Windows[1], plans[1].Windows[0]} {
		if unaffected.Used != 0.8 || unaffected.GiftedReset != nil || unaffected.LastGiftedReset != nil {
			t.Fatalf("unrelated window changed %+v", unaffected)
		}
	}
	in.Accounts[0].Reading.Seen = now
	in.Accounts[0].Reading.Windows = append([]usage.Window(nil), a.Reading.Windows...)
	in.Accounts[0].Reading.Windows[0].Used = 0.12
	in.Samples = []usage.LimitSample{{Account: a.Key, Minutes: usage.SessionMinutes, Time: a.Reading.Seen, Resets: reset, UsedPercent: 10}}
	fresh := Build(in)[0].Windows[0]
	if fresh.Used != 0.12 || fresh.GiftedReset != nil || fresh.Exhaustion != nil || !fresh.Resets.Equal(reset) ||
		fresh.LastGiftedReset == nil || !fresh.LastGiftedReset.Equal(marker.At) {
		t.Fatalf("a post-gift reading should win without learning across the reset: %+v", fresh)
	}
}

func TestAdaptiveExhaustionLearnsAcrossCycles(t *testing.T) {
	a := account("google/gemini", "google", "standard", usage.ReadingOffline, now)
	sample := func(at, reset time.Time, percent float64) usage.LimitSample {
		return usage.LimitSample{Account: a.Key, Provider: a.Provider, Plan: a.Plan,
			Time: at, Resets: reset, Label: "model quota", UsedPercent: percent}
	}
	reset := now.Add(2 * time.Hour)
	in := usage.PlanInput{Now: now, Accounts: []usage.Account{a}}
	for _, days := range []int{-3, -2, -1, 0} {
		for i := range 4 {
			in.History = append(in.History, sample(now.AddDate(0, 0, days).Add(time.Duration(i-3)*30*time.Minute),
				reset.AddDate(0, 0, days), float64(10+i*10)))
		}
	}
	w := Build(in)[0].Windows[0]
	if w.Exhaustion == nil || w.Exhaustion.Confidence != usage.ForecastHigh || w.Exhaustion.Samples != 12 ||
		w.Exhaustion.ExhaustsAt != nil || !near(w.Exhaustion.ProjectedUsed, 0.8) {
		t.Fatalf("history did not support the expected forecast: %+v", w.Exhaustion)
	}
}

func TestAdaptiveExhaustionAccumulatesFrequentReadings(t *testing.T) {
	a := codexAccount(usage.ReadingOffline)
	reset := now.Add(2 * time.Hour)
	in := usage.PlanInput{Now: now, Accounts: []usage.Account{a}}
	for i := range 10 {
		in.Samples = append(in.Samples, usage.LimitSample{Account: a.Key, Provider: a.Provider,
			Time: now.Add(time.Duration(i-9) * 20 * time.Second), Resets: reset, Minutes: usage.SessionMinutes,
			UsedPercent: 20 + float64(i)*0.5})
	}
	f := Build(in)[0].Windows[0].Exhaustion
	if f == nil || f.Samples != 3 || f.ExhaustsAt == nil || !near(f.ProjectedUsed, 2.045) {
		t.Fatalf("frequent observations did not yield three non-overlapping intervals: %+v", f)
	}
}

func TestStaleSingleWeeklyObservationCannotForecast(t *testing.T) {
	in := trendInput()
	in.Accounts[0].Reading.Seen = now.Add(-13 * time.Hour)
	in.Accounts[0].Reading.Windows[0].Used = 0.5
	w := Build(in)[0].Windows[0]
	if w.Exhaustion != nil || w.HasPace || w.HasForecast || !w.RunsOut.IsZero() {
		t.Fatalf("stale weekly fallback forecast %+v", w)
	}
	in.Accounts[0].Reading.Seen = now
	if w := Build(in)[0].Windows[0]; !w.HasPace {
		t.Fatalf("fresh weekly observation did not retain fallback pace: %+v", w)
	}
}

func TestAdaptiveExhaustionWeightsTimeRatherThanPollingFrequency(t *testing.T) {
	a := codexAccount(usage.ReadingOffline)
	reset := now.Add(4 * time.Hour)
	shift := func(minute int, percent float64) usage.LimitSample {
		return usage.LimitSample{Account: a.Key, Provider: a.Provider,
			Time: now.Add(time.Duration(minute) * time.Minute), Resets: reset,
			Minutes: usage.SessionMinutes, UsedPercent: percent}
	}
	in := usage.PlanInput{Now: now, Accounts: []usage.Account{a}, Samples: []usage.LimitSample{
		shift(-100, 20), shift(-10, 20), shift(0, 30),
	}}
	coarse := Build(in)[0].Windows[0].Exhaustion
	in.Samples = in.Samples[:2]
	for i := 1; i <= 10; i++ {
		in.Samples = append(in.Samples, shift(i-10, 20+float64(i)))
	}
	dense := Build(in)[0].Windows[0].Exhaustion
	if coarse == nil || dense == nil || dense.Samples != 11 || coarse.Samples != 2 ||
		!near(dense.ProjectedUsed, coarse.ProjectedUsed) || dense.ProjectedUsed > 1 {
		t.Fatalf("the same usage trace at two cadences gave coarse %+v and dense %+v", coarse, dense)
	}
}

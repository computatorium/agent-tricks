package plan

import (
	"math"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

var now = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

func day(month time.Month, d, hour int) time.Time {
	return time.Date(2026, month, d, hour, 0, 0, 0, time.UTC)
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// dollarPricer prices an event at one dollar per output token; the model "unpriced" has no price.
type dollarPricer struct{}

func (dollarPricer) Resolve(string, string) (usage.Rates, usage.Priced) {
	return usage.Rates{}, usage.PricedNone
}
func (dollarPricer) Status() usage.PriceStatus { return usage.PriceStatus{} }
func (dollarPricer) Cost(e usage.Event) (float64, usage.Priced) {
	if e.Model == "unpriced" {
		return 0, usage.PricedNone
	}
	return float64(e.Output), usage.PricedExact
}

func spend(at time.Time, dollars int64) usage.Event {
	return usage.Event{Time: at, Harness: "claude", Provider: "anthropic", Model: "m", Output: dollars}
}

func TestPace(t *testing.T) {
	resets := now.Add(84 * time.Hour) // the week started 3.5 days ago
	tests := []struct {
		name     string
		window   usage.Window
		seen     time.Time
		pace     float64
		hasPace  bool
		runsOut  time.Time
		sentinel string
	}{
		{"on track", usage.Window{Minutes: usage.WeekMinutes, Used: 0.3, Resets: resets}, now, 0.6, true, time.Time{}, ""},
		{"runs out before the reset", usage.Window{Minutes: usage.WeekMinutes, Used: 0.6, Resets: resets}, now,
			1.2, true, resets.Add(-7 * 24 * time.Hour).Add(time.Duration(float64(84*time.Hour) / 0.6)), ""},
		{"runs out no earlier than now", usage.Window{Minutes: usage.WeekMinutes, Used: 0.99, Resets: resets}, now.Add(-24 * time.Hour),
			0.99 * 168 / 60, true, now, ""},
		{"already full", usage.Window{Minutes: usage.WeekMinutes, Used: 1, Resets: resets}, now, 2, true, time.Time{}, ""},
		{"nothing used", usage.Window{Minutes: usage.WeekMinutes, Resets: resets}, now, 0, false, time.Time{}, ""},
		{"five-hour window", usage.Window{Minutes: usage.SessionMinutes, Used: 0.5, Resets: now.Add(time.Hour)}, now, 0, false, time.Time{}, ""},
		{"already reset", usage.Window{Minutes: usage.WeekMinutes, Used: 0.5, Resets: now.Add(-time.Hour)}, now, 0, false, time.Time{}, ""},
		{"seen just after the start", usage.Window{Minutes: usage.WeekMinutes, Used: 0.5, Resets: resets}, resets.Add(-167 * time.Hour), 0, false, time.Time{}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			w := test.window
			pace(&w, test.seen, now)
			if w.HasPace != test.hasPace || !near(w.Pace, test.pace) || !w.RunsOut.Equal(test.runsOut) {
				t.Fatalf("pace %v (%v) runs out %v; want %v (%v) %v", w.Pace, w.HasPace, w.RunsOut, test.pace, test.hasPace, test.runsOut)
			}
		})
	}
}

func TestGroups(t *testing.T) {
	reset := day(11, 21, 0)
	samples := []usage.LimitSample{
		{Time: day(11, 15, 1), Plan: "Max", Minutes: usage.WeekMinutes, UsedPercent: 10, Resets: reset},
		{Time: day(11, 16, 1), Plan: "Max", Minutes: usage.WeekMinutes, UsedPercent: 30, Resets: reset.Add(2 * time.Second)}, // same window
		{Time: day(11, 17, 1), Plan: "pro", Minutes: usage.WeekMinutes, UsedPercent: 20, Resets: reset.Add(-time.Second)},
		{Time: day(11, 17, 2), Plan: "max", Minutes: usage.SessionMinutes, UsedPercent: 50, Resets: day(11, 17, 5)},
		{Time: day(11, 10, 1), Plan: "max", Minutes: usage.WeekMinutes, UsedPercent: 5, Resets: reset.Add(-7 * 24 * time.Hour)},
	}
	weekly := groups(samples, usage.WeekMinutes)
	if len(weekly) != 2 {
		t.Fatalf("weekly groups %+v", weekly)
	}
	if g := weekly[0]; g.peak != 30 || !g.at.Equal(day(11, 16, 1)) || g.plan != "max" || !g.resets.Equal(reset) {
		// The highest reading and the moment it was first seen, with its plan.
		t.Errorf("first group %+v", g)
	}
	if g := weekly[1]; g.peak != 5 {
		t.Errorf("second group %+v", g)
	}
	if all := groups(samples, 0); len(all) != 3 || all[1].minutes != usage.SessionMinutes {
		t.Errorf("all groups %+v", all)
	}
	// The plan follows the highest reading.
	switched := groups([]usage.LimitSample{
		{Time: day(11, 1, 0), Plan: "pro", Minutes: usage.WeekMinutes, UsedPercent: 10, Resets: reset},
		{Time: day(11, 2, 0), Plan: "max", Minutes: usage.WeekMinutes, UsedPercent: 20, Resets: reset},
	}, 0)
	if switched[0].plan != "max" {
		t.Errorf("%+v", switched)
	}
}

func TestMeasure(t *testing.T) {
	c := newCosts([]usage.Event{
		spend(day(11, 3, 0), 100), spend(day(11, 10, 0), 50), spend(day(11, 12, 0), 30), spend(day(5, 1, 0), 500),
	}, dollarPricer{}, func(usage.Event) bool { return true })
	weekly := []group{
		{plan: "max", resets: day(11, 7, 0), peak: 50, at: day(11, 5, 0)},   // $100 in the week up to the peak: 200 a week
		{plan: "max", resets: day(11, 14, 0), peak: 20, at: day(11, 13, 0)}, // $80 at 20%: 400
		{plan: "max", resets: day(11, 21, 0), peak: 9, at: day(11, 17, 0)},  // too little used to say anything
		{plan: "pro", resets: day(11, 14, 0), peak: 50, at: day(11, 13, 0)}, // $80 at 50%: 160
		{plan: "pro", resets: day(11, 28, 0), peak: 40, at: day(11, 25, 0)}, // no spend in that week
		{plan: "pro", resets: day(5, 8, 0), peak: 50, at: day(5, 7, 0)},     // too old
	}
	got := measure(weekly, c, now)
	if len(got) != 2 || !near(got["max"].value, 300) || got["max"].weeks != 2 || !near(got["pro"].value, 160) || got["pro"].weeks != 1 {
		t.Errorf("measure = %+v", got)
	}
}

func TestMedian(t *testing.T) {
	for _, test := range []struct {
		in   []float64
		want float64
	}{{[]float64{5}, 5}, {[]float64{3, 1, 2}, 2}, {[]float64{4, 1, 2, 3}, 2.5}} {
		if got := median(test.in); got != test.want {
			t.Errorf("median(%v) = %v", test.in, got)
		}
	}
}

func TestCostsBetween(t *testing.T) {
	c := newCosts([]usage.Event{spend(day(11, 3, 0), 1), spend(day(11, 5, 0), 2), spend(day(11, 5, 0), 4), spend(day(11, 9, 0), 8), {Time: day(11, 5, 0), Model: "unpriced"}},
		dollarPricer{}, func(e usage.Event) bool { return true })
	for _, test := range []struct {
		lo, hi time.Time
		want   float64
	}{
		{day(11, 3, 0), day(11, 9, 0), 15}, {day(11, 4, 0), day(11, 5, 0), 6}, {day(11, 6, 0), day(11, 8, 0), 0},
		{time.Time{}, day(11, 3, 0), 1}, {day(11, 9, 1), day(11, 1, 0), 0},
	} {
		if got := c.between(test.lo, test.hi); got != test.want {
			t.Errorf("between(%v, %v) = %v, want %v", test.lo, test.hi, got, test.want)
		}
	}
	if !c.startedBefore(day(11, 4, 0)) || c.startedBefore(day(11, 3, 0)) {
		t.Error("startedBefore")
	}
}

func TestVerdictBranches(t *testing.T) {
	cur := usage.Tier{Name: "Max", Price: 100, FiveHour: false}
	tests := []struct {
		name     string
		option   usage.TierOption
		peak     float64
		hasPeak  bool
		hits     int
		want     string
		good, ok bool
	}{
		{"bigger tier, one hit", usage.TierOption{Price: 200}, 0.5, true, 1, "would help: 1 limit hit in 30d", true, true},
		{"bigger tier, hits", usage.TierOption{Price: 200}, 0.5, true, 3, "would help: 3 limit hits in 30d", true, true},
		{"bigger tier, no history", usage.TierOption{Price: 200}, 0, false, 0, "no limit history yet", false, false},
		{"bigger tier, near the limit", usage.TierOption{Price: 200}, 0.93, true, 0, "worth a look: peak week 93%", true, true},
		{"bigger tier, not needed", usage.TierOption{Price: 200}, 0.4, true, 0, "not needed: peak week 40%", false, true},
		{"smaller tier, unknown allowance", usage.TierOption{Price: 20}, 0.4, true, 0, "allowance not published", false, false},
		{"smaller tier, no history", usage.TierOption{Price: 20}, 0, false, 0, "no limit history yet", false, false},
		{"smaller tier fits", usage.TierOption{Price: 20, Need: 0.5, HasNeed: true}, 0.1, true, 0, "would fit · saves $80/mo", true, true},
		{"smaller tier fits and adds a limit", usage.TierOption{Price: 20, Need: 0.5, HasNeed: true, FiveHour: true}, 0.1, true, 0, "would fit · saves $80/mo · adds a 5-hour limit", true, true},
		{"smaller tier too small", usage.TierOption{Price: 20, Need: 0.9, HasNeed: true}, 0.9, true, 0, "too small", false, true},
		{"smaller tier but limits were hit", usage.TierOption{Price: 20, Need: 0.2, HasNeed: true}, 0.2, true, 2, "too small", false, true},
		{"smaller tier at the edge", usage.TierOption{Price: 20, Need: 0.8, HasNeed: true}, 0.8, true, 0, "would fit · saves $80/mo", true, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			o := test.option
			verdict(&o, cur, test.peak, test.hasPeak, test.hits)
			if o.Verdict != test.want || o.Good != test.good || o.HasGood != test.ok {
				t.Fatalf("verdict %q good=%v known=%v; want %q %v %v", o.Verdict, o.Good, o.HasGood, test.want, test.good, test.ok)
			}
		})
	}
}

func catalog() usage.PlanCatalog {
	return usage.PlanCatalog{
		Provider: "anthropic", Name: "Claude", Harness: "claude", Notes: []string{"Ultra has no 5-hour limit once verified."},
		Tiers: []usage.Tier{
			{Key: "pro", Name: "Pro", Price: 20, Weekly: 1, FiveHour: true},
			{Key: "max", Name: "Max", Price: 100, Weekly: 5, FiveHour: true, APICredit: 100},
			{Key: "ultra", Name: "Ultra", Price: 200, Weekly: 10, APICredit: 200},
		},
	}
}

func weekSample(plan string, at, resets time.Time, percent float64) usage.LimitSample {
	return usage.LimitSample{Time: at, Provider: "anthropic", Account: "anthropic/max", Plan: plan, Minutes: usage.WeekMinutes, UsedPercent: percent, Resets: resets}
}

func claudeAccount(used float64) usage.Account {
	return usage.Account{
		Key: "anthropic/max", Provider: "anthropic", Kind: usage.AccountSubscription, Harness: "claude", Plan: "max",
		Reading: usage.Reading{State: usage.ReadingLive, Seen: now, Windows: []usage.Window{
			{Label: usage.LabelWeekly, Minutes: usage.WeekMinutes, Used: used, Resets: day(11, 21, 0)},
		}},
	}
}

func trendInput() usage.PlanInput {
	return usage.PlanInput{
		Now: now, Pricer: dollarPricer{}, Catalogs: []usage.PlanCatalog{catalog()}, Accounts: []usage.Account{claudeAccount(0.4)},
		Samples: []usage.LimitSample{
			weekSample("max", day(11, 13, 0), day(11, 14, 0), 50), // week 6 of 8
			weekSample("max", day(11, 6, 0), day(11, 7, 0), 20),   // week 5
		},
		Events: []usage.Event{spend(day(10, 25, 0), 30), spend(day(11, 3, 0), 50), spend(day(11, 13, 0), 100), spend(day(11, 15, 0), 20)},
	}
}

func TestBuildTrendValueAndOptions(t *testing.T) {
	plans := Build(trendInput())
	if len(plans) != 1 {
		t.Fatalf("plans %+v", plans)
	}
	p := plans[0]
	// Measured: the week of the 50% window cost $100 (200 a week), of the 20% window $50 (250), of the live one $20 at 40% (50).
	if !near(p.WeeklyValue, 200) || p.MeasuredWeeks != 3 {
		t.Errorf("weekly value %v over %d weeks", p.WeeklyValue, p.MeasuredWeeks)
	}
	want := []usage.WeekShare{{}, {}, {}, {}, {Used: 0.15, Known: true}, {Used: 0.2, Known: true}, {Used: 0.5, Known: true}, {Used: 0.4, Known: true}}
	if len(p.Weeks) != len(want) {
		t.Fatalf("weeks %+v", p.Weeks)
	}
	for i, w := range want {
		if p.Weeks[i].Known != w.Known || !near(p.Weeks[i].Used, w.Used) {
			t.Errorf("week %d = %+v, want %+v", i, p.Weeks[i], w)
		}
	}
	if !p.Estimated || !p.HasPeak || !near(p.Peak, 0.5) || !near(p.Spend, 200) {
		t.Errorf("estimated %v peak %v/%v spend %v", p.Estimated, p.Peak, p.HasPeak, p.Spend)
	}
	if p.Tier != "Max" || !p.HasPrice || p.Price != 100 || p.APICredit != 100 || p.Name != "Claude" || p.HitCount() != 0 {
		t.Errorf("plan %+v", p)
	}
	byName := map[string]usage.TierOption{}
	for _, o := range p.Options {
		byName[o.Name] = o
	}
	pro, max, ultra := byName["Pro"], byName["Max"], byName["Ultra"]
	if !max.Current || max.Multiple != 1 || !near(max.Need, 0.5) {
		t.Errorf("current option %+v", max)
	}
	if !near(pro.Multiple, 0.2) || pro.Basis != "published" || !near(pro.Need, 2.5) || !near(pro.WeeklyValue, 40) ||
		pro.Verdict != "too small" || pro.HasGood && pro.Good {
		t.Errorf("pro %+v", pro)
	}
	if !near(ultra.Multiple, 2) || !near(ultra.WeeklyValue, 400) || !near(ultra.Need, 0.25) || ultra.Verdict != "not needed: peak week 50%" {
		t.Errorf("ultra %+v", ultra)
	}
	if len(p.Notes) < 1 || p.Notes[0] != catalog().Notes[0] {
		t.Errorf("notes %q", p.Notes)
	}
}

func TestBuildAddsSpendSinceTheReading(t *testing.T) {
	in := trendInput()
	in.Accounts[0].Reading.Seen = now.Add(-6 * time.Hour)
	in.Events = append(in.Events, spend(now.Add(-time.Hour), 40)) // $40 of a $200 week since the reading: +20 points
	p := Build(in)[0]
	if got := p.Weeks[7].Used; !near(got, 0.4+40/p.WeeklyValue) {
		t.Errorf("current week %v", got)
	}
}

func TestBuildWeekAfterTheLastWindowReset(t *testing.T) {
	in := trendInput()
	in.Now = day(11, 23, 0) // the live window reset on the 21st: the trend ends with the week that followed
	in.Accounts[0].Reading.Seen = day(11, 20, 0)
	p := Build(in)[0]
	if p.Windows[0].Used != 0 {
		t.Errorf("a window that has reset must show 0 used, got %v", p.Windows[0].Used)
	}
	// Anchor is the 28th; the 14th window (50%) is two weeks back.
	if !p.Weeks[5].Known || !near(p.Weeks[5].Used, 0.5) {
		t.Errorf("weeks %+v", p.Weeks)
	}
}

func TestBuildHits(t *testing.T) {
	in := trendInput()
	in.Samples = append(in.Samples,
		usage.LimitSample{Time: day(11, 10, 0), Provider: "anthropic", Account: "anthropic/max", Plan: "max", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: day(11, 10, 5)},
		usage.LimitSample{Time: day(11, 11, 0), Provider: "anthropic", Account: "anthropic/max", Plan: "max", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: day(11, 11, 5)},
		usage.LimitSample{Time: day(9, 1, 0), Provider: "anthropic", Account: "anthropic/max", Plan: "max", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: day(9, 1, 5)},     // too old
		usage.LimitSample{Time: day(11, 12, 0), Provider: "anthropic", Account: "anthropic/max", Plan: "pro", Minutes: usage.SessionMinutes, UsedPercent: 100, Resets: day(11, 12, 5)}, // another plan
	)
	in.Hits = []usage.LimitHit{
		{Time: day(11, 11, 1), Provider: "anthropic", Account: "anthropic/max", Minutes: usage.SessionMinutes, Resets: day(11, 11, 5)}, // the same window as a sample
		{Time: day(11, 16, 1), Provider: "anthropic", Account: "anthropic/max", Minutes: usage.WeekMinutes, Resets: day(11, 21, 0)},
		{Time: day(11, 16, 1), Provider: "anthropic", Account: "anthropic/other", Minutes: usage.WeekMinutes, Resets: day(11, 21, 0)},
		{Time: day(9, 16, 1), Provider: "anthropic", Account: "anthropic/max", Minutes: usage.WeekMinutes, Resets: day(9, 21, 0)},
		{Time: day(11, 16, 1), Provider: "anthropic", Account: "anthropic/max", Minutes: 60, Resets: day(11, 16, 2)},
	}
	p := Build(in)[0]
	if p.Hits[usage.LabelFiveHour] != 2 || p.Hits[usage.LabelWeekly] != 1 || p.Hits["limit"] != 1 || p.HitCount() != 4 {
		t.Errorf("hits %v", p.Hits)
	}
	for _, o := range p.Options {
		if o.Name == "Ultra" && !strings.HasPrefix(o.Verdict, "would help: 4 limit hits") {
			t.Errorf("ultra verdict %q", o.Verdict)
		}
	}
}

func TestForecastFromRecentBurn(t *testing.T) {
	in := trendInput()
	in.Events = append(in.Events, spend(now.Add(-12*time.Hour), 24)) // $24 in the last day: $1 an hour; a week is $200
	p := Build(in)[0]
	w := p.Windows[0]
	// 0.4 used and nothing since the reading, plus 60 hours to the reset at 1/200 of a week per hour: 0.4 + 0.3.
	if !w.HasForecast || !near(w.Forecast, 0.4+60.0/200) {
		t.Errorf("forecast %v (%v)", w.Forecast, w.HasForecast)
	}
	in.Accounts[0].Reading.Windows[0].Resets = now.Add(-time.Hour)
	if p := Build(in)[0]; p.Windows[0].HasForecast {
		t.Error("a window that has reset has no forecast")
	}
}

package plan

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

const (
	weeksShown = 8  // weeks in a plan's trend
	peakWeeks  = 4  // weeks whose busiest decides whether another tier would fit
	hitDays    = 30 // how far back limit hits and plan value look
	// forecastBasis is how much recent burn a projection to the reset follows.
	forecastBasis = 24 * time.Hour
	minMeasured   = 2 // weeks on each of two tiers before their ratio is trusted
	// sinceFloor is the smallest share of a week worth adding to a figure that
	// is a little out of date.
	sinceFloor = 0.005
	// fitShare is how much of a tier's weekly allowance the busiest week may use for the tier to fit.
	fitShare   = 0.8
	worthLook  = 0.9 // a peak week above this share makes a bigger tier worth a look
	hundredPct = 100.0
)

// pace projects a weekly window to its reset from the rate up to the moment it
// was seen, and says when it runs out if that comes first.
func pace(w *usage.Window, seen, now time.Time) {
	length := time.Duration(w.Minutes) * time.Minute
	start := w.Resets.Add(-length)
	elapsed := seen.Sub(start)
	if w.Minutes != usage.WeekMinutes || !w.Resets.After(now) || w.Used <= 0 ||
		elapsed < length/20 || elapsed > length {
		return
	}
	w.Pace, w.HasPace = w.Used*float64(length)/float64(elapsed), true
	if w.Pace > 1 && w.Used < 1 {
		w.RunsOut = start.Add(time.Duration(float64(elapsed) / w.Used))
		if w.RunsOut.Before(now) {
			w.RunsOut = now
		}
	}
}

// moneyText writes a whole-dollar amount without a trailing .0.
func moneyText(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// verdict says in a few words whether moving from tier cur to option o looks
// worthwhile.
func verdict(o *usage.TierOption, cur usage.Tier, peak float64, hasPeak bool, hits int) {
	change := o.Price - cur.Price
	set := func(text string, good bool) {
		o.Verdict, o.Good, o.HasGood = text, good, true
	}
	switch {
	case change > 0 && hits > 0:
		plural := "s"
		if hits == 1 {
			plural = ""
		}
		set(fmt.Sprintf("would help: %d limit hit%s in %dd", hits, plural, hitDays), true)
	case change > 0 && !hasPeak:
		o.Verdict = "no limit history yet"
	case change > 0 && peak >= worthLook:
		set(fmt.Sprintf("worth a look: peak week %.0f%%", peak*hundredPct), true)
	case change > 0:
		set(fmt.Sprintf("not needed: peak week %.0f%%", peak*hundredPct), false)
	case !o.HasNeed && hasPeak:
		o.Verdict = "allowance not published"
	case !o.HasNeed:
		o.Verdict = "no limit history yet"
	case o.Need <= fitShare && hits == 0:
		text := "would fit · saves $" + moneyText(-change) + "/mo"
		if o.FiveHour && !cur.FiveHour {
			text += " · adds a 5-hour limit"
		}
		set(text, true)
	default:
		set("too small", false)
	}
}

// analysis is one account's plan being filled in.
type analysis struct {
	plan    *usage.Plan
	catalog usage.PlanCatalog
	raw     string // the plan's name in the samples
	samples []usage.LimitSample
	hits    []usage.LimitHit
	costs   *costs
	now     time.Time
	gifts   []time.Time
}

// run fills in a plan's trend, limit hits, value and options.
func (a *analysis) run() {
	weekly := groups(a.samples, usage.WeekMinutes)
	measured := measure(slices.DeleteFunc(slices.Clone(weekly), func(g group) bool {
		return slices.ContainsFunc(a.gifts, func(at time.Time) bool {
			return !at.Before(g.resets.Add(-week)) && at.Before(g.resets)
		})
	}), a.costs, a.now)
	a.trend(weekly, measured[a.raw])
	a.forecastWindows()
	a.countHits()
	a.plan.Spend = a.costs.between(a.now.AddDate(0, 0, -hitDays), a.now)
	if tier, found := a.currentTier(); found {
		a.options(tier, measured)
	}
}

// forecastWindows projects each live weekly window to its reset from the last
// day's burn at API prices, relative to what a full week is worth. Without a
// measured weekly value there is nothing to convert dollars with.
func (a *analysis) forecastWindows() {
	p := a.plan
	perHour := 0.0
	if p.WeeklyValue > 0 {
		perHour = a.costs.between(a.now.Add(-forecastBasis), a.now) / forecastBasis.Hours() / p.WeeklyValue
	}
	for i := range p.Windows {
		w := &p.Windows[i]
		if w.Exhaustion != nil {
			w.Forecast, w.HasForecast = w.Exhaustion.ProjectedUsed, true
		} else if p.WeeklyValue > 0 && w.Label == usage.LabelWeekly && w.HasPace && w.Resets.After(a.now) &&
			(len(a.gifts) == 0 || a.gifts[len(a.gifts)-1].Before(w.Resets.Add(-week))) {
			since := a.costs.between(w.ObservedAt, a.now) / p.WeeklyValue
			w.Forecast, w.HasForecast = w.Used+since+perHour*w.Resets.Sub(a.now).Hours(), true
		}
	}
}

func (a *analysis) currentTier() (usage.Tier, bool) {
	for _, tier := range a.catalog.Tiers {
		if tier.Key != "" && strings.EqualFold(tier.Key, a.plan.Tier) {
			return tier, true
		}
	}
	return usage.Tier{}, false
}

// anchor is the end of the last week in the trend: the live window's reset,
// or, if the last window seen has since reset, the next one taken to follow on from it.
func (a *analysis) anchor() (end time.Time, live bool) {
	current := weeklyWindow(a.plan.Windows)
	if current == nil || current.Resets.IsZero() {
		return a.now, false
	}
	if current.Resets.After(a.now) {
		return current.Resets, true
	}
	weeksPast := math.Ceil(float64(a.now.Sub(current.Resets)) / float64(week))
	return current.Resets.Add(time.Duration(weeksPast) * week), false
}

func weeklyWindow(windows []usage.Window) *usage.Window {
	for i := range windows {
		if windows[i].Label == usage.LabelWeekly {
			return &windows[i]
		}
	}
	return nil
}

// trend fills in one figure per week from the limit window that ended nearest
// to it, then estimates weeks with no figure from what was spent in them.
func (a *analysis) trend(weekly []group, m measurement) {
	p := a.plan
	anchor, live := a.anchor()
	weeks := make([]usage.WeekShare, weeksShown)
	onPlan := make([]bool, weeksShown)
	for _, g := range weekly {
		offset := math.Floor(float64(anchor.Sub(g.resets))/float64(week) + 0.5)
		i := weeksShown - 1 - int(offset)
		if i >= 0 && i < weeksShown && g.peak/hundredPct >= weeks[i].Used {
			weeks[i] = usage.WeekShare{Used: g.peak / hundredPct, Known: true}
			onPlan[i] = samePlan(g.plan, a.raw)
		}
	}
	if m.weeks > 0 {
		p.WeeklyValue, p.MeasuredWeeks = m.value, m.weeks
		observed := weeks[weeksShown-1].Known
		for i := range weeks {
			end := anchor.Add(-time.Duration(weeksShown-1-i) * week)
			if !weeks[i].Known && a.costs.startedBefore(end) {
				weeks[i] = usage.WeekShare{Used: a.costs.between(end.Add(-week), minTime(end, a.now)) / m.value, Known: true}
				onPlan[i], p.Estimated = true, true
			}
		}
		// The figure for the week in progress is as old as the reading; add what was spent since.
		if live && observed {
			if since := a.costs.between(p.Seen, a.now) / m.value; since >= sinceFloor {
				weeks[weeksShown-1].Used += since
				p.Estimated = true
			}
		}
	}
	p.Weeks = weeks
	for i := weeksShown - peakWeeks; i < weeksShown; i++ {
		if weeks[i].Known && onPlan[i] && (!p.HasPeak || weeks[i].Used > p.Peak) {
			p.Peak, p.HasPeak = weeks[i].Used, true
		}
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// countHits counts windows of this plan that reached 100% in the last 30
// days, from samples and from rejections the harness logged. A window seen
// both ways counts once.
func (a *analysis) countHits() {
	since := a.now.AddDate(0, 0, -hitDays)
	hit := map[windowKey]int{}
	for _, g := range groups(a.samples, 0) {
		if g.peak >= hundredPct && samePlan(g.plan, a.raw) && !g.at.Before(since) {
			hit[keyOf(g.minutes, g.resets)] = g.minutes
		}
	}
	for _, h := range a.hits {
		if !h.Time.Before(since) {
			hit[keyOf(h.Minutes, h.Resets)] = h.Minutes
		}
	}
	for _, minutes := range hit {
		a.plan.Hits[hitLabel(minutes)]++
	}
}

func hitLabel(minutes int) string {
	switch minutes {
	case usage.SessionMinutes:
		return usage.LabelFiveHour
	case usage.WeekMinutes:
		return usage.LabelWeekly
	}
	return "limit"
}

// options compares every tier of the catalog with the current one.
func (a *analysis) options(cur usage.Tier, measured map[string]measurement) {
	p := a.plan
	p.Tier, p.Price, p.HasPrice, p.APICredit = cur.Name, cur.Price, true, cur.APICredit
	p.Notes = append(p.Notes, a.catalog.Notes...)
	for _, t := range a.catalog.Tiers {
		o := usage.TierOption{Name: t.Name, Price: t.Price, Current: t == cur, FiveHour: t.FiveHour, APICredit: t.APICredit}
		if o.Current {
			o.Multiple, o.WeeklyValue, o.Need, o.HasNeed = 1, p.WeeklyValue, p.Peak, p.HasPeak
		} else {
			a.compare(&o, t, cur, measured)
			verdict(&o, cur, p.Peak, p.HasPeak, p.HitCount())
		}
		p.Options = append(p.Options, o)
	}
}

// compare sets an option's allowance relative to the current tier: the
// published ratio where both tiers have one, else the ratio of what the user's
// own weeks on both tiers were worth.
func (a *analysis) compare(o *usage.TierOption, t, cur usage.Tier, measured map[string]measurement) {
	p := a.plan
	other, mine := measured[strings.ToLower(t.Key)], measured[a.raw]
	switch {
	case t.Weekly > 0 && cur.Weekly > 0:
		o.Multiple, o.Basis = t.Weekly/cur.Weekly, "published"
	case t.Key != "" && other.weeks >= minMeasured && mine.weeks >= minMeasured:
		o.Multiple, o.Basis = other.value/mine.value, "measured"
	}
	if o.Multiple > 0 && p.WeeklyValue > 0 {
		o.WeeklyValue = p.WeeklyValue * o.Multiple
	}
	if o.Multiple > 0 && p.HasPeak {
		o.Need, o.HasNeed = p.Peak/o.Multiple, true
	}
}

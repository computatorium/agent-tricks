package usage

import (
	"sort"
	"time"
)

const (
	recentWindow = time.Hour
	burnWindow   = 15 * time.Minute
	rateWindow   = 5 * time.Minute
	trendBuckets = 48
)

// trendWindow is where the trend chart starts, how wide a bucket is, how many
// buckets there are and what to call them.
type trendWindow struct {
	start time.Time
	width time.Duration
	count int
	label string
}

func localMidnight(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// window lays out the trend chart for a filter. first is the oldest event the
// filter's dimensions select, used when the span has no calendar length.
func window(f Filter, now, first time.Time) trendWindow {
	midnight := localMidnight(now)
	if f.Since.IsZero() && f.Until.IsZero() {
		switch f.EffectiveRange() {
		case RangeToday:
			return trendWindow{midnight, 30 * time.Minute, 48, "per 30m"}
		case Range7d:
			return trendWindow{midnight.AddDate(0, 0, -6), 4 * time.Hour, 42, "per 4h"}
		case Range30d:
			return trendWindow{midnight.AddDate(0, 0, -29), 24 * time.Hour, 30, "per day"}
		}
	}
	start, end := now.Add(-24*time.Hour), now
	if !first.IsZero() && first.Before(start) {
		start = first
	}
	label := "all time"
	if !f.Since.IsZero() || !f.Until.IsZero() {
		label = "selected period"
		if !f.Since.IsZero() {
			start = f.Since
		}
		if !f.Until.IsZero() {
			end = f.Until
		}
	}
	return trendWindow{start, max(end.Sub(start)/trendBuckets, time.Second), trendBuckets, label}
}

// previousSpan is the span one period earlier that Stats.Previous covers; ok
// is false for all time, which has no earlier span. Calendar ranges shift by
// whole local days, so today compares with yesterday up to the same time.
func previousSpan(f Filter, start, end time.Time) (lo, hi time.Time, ok bool) {
	if f.Since.IsZero() && f.Until.IsZero() {
		if days := f.EffectiveRange().Days(); days > 0 {
			return start.AddDate(0, 0, -days), end.AddDate(0, 0, -days), true
		}
		return lo, hi, false
	}
	if start.IsZero() {
		return lo, hi, false
	}
	span := end.Sub(start)
	return start.Add(-span), end.Add(-span), true
}

type sessionKey struct{ harness, id string }

type sessionAccumulator struct {
	row    SessionRow
	models map[string]float64
}

type aggregator struct {
	stats    *Stats
	filter   Filter
	pricer   Pricer
	labelOf  func(string) string
	now      time.Time
	trend    trendWindow
	prevLo   time.Time
	prevHi   time.Time
	hasPrev  bool
	sessions map[sessionKey]*sessionAccumulator
	live     map[sessionKey]bool
	burn     float64
	rate     float64
	series   []float64
	inPeriod func(time.Time) bool
}

// Aggregate summarises the events the filter selects as of now: totals and
// breakdowns for the filter's period, and recent activity (the last hour,
// burn, rate, active sessions) that ignores the period but follows the
// filter's other dimensions. Breakdown rows that fail the filter's cost and
// token thresholds are left out; Total is not.
func Aggregate(events []Event, pricer Pricer, filter Filter, now time.Time) Stats {
	return AggregateWith(events, pricer, filter, now, nil)
}

// AggregateWith is Aggregate with account filter terms also matched against
// account labels; labelOf maps Account.Key to Account.Label and may be nil.
func AggregateWith(events []Event, pricer Pricer, filter Filter, now time.Time, labelOf func(key string) string) Stats {
	s := Stats{
		Range: filter.EffectiveRange(), Now: now,
		Models: map[string]Row{}, Providers: map[string]Row{}, Accounts: map[string]Row{}, Unassigned: map[string]Row{},
		Harnesses: map[HarnessKey]Row{}, Projects: map[string]Row{},
	}
	a := &aggregator{stats: &s, filter: filter, pricer: pricer, labelOf: labelOf, now: now,
		sessions: map[sessionKey]*sessionAccumulator{}, live: map[sessionKey]bool{}}
	var first time.Time
	if filter.EffectiveRange() == RangeAll || !filter.Since.IsZero() || !filter.Until.IsZero() {
		first = a.firstEvent(events)
	}
	a.trend = window(filter, now, first)
	s.SeriesLabel, s.SeriesStart, s.SeriesWidth = a.trend.label, a.trend.start, a.trend.width
	a.series = make([]float64, a.trend.count)
	a.inPeriod = filter.PeriodTest(now)
	start, end := filter.Period(now)
	a.prevLo, a.prevHi, a.hasPrev = previousSpan(filter, start, end)
	for _, e := range events {
		a.observe(e)
	}
	s.Series = a.series
	s.SessionCount = len(a.sessions)
	s.Burn = a.burn * float64(time.Hour/burnWindow)
	s.Rate = a.rate / rateWindow.Minutes()
	s.Active = len(a.live)
	a.finish()
	return s
}

func (a *aggregator) firstEvent(events []Event) time.Time {
	var first time.Time
	for _, e := range events {
		if !e.Time.IsZero() && (first.IsZero() || e.Time.Before(first)) && a.filter.MatchWith(e, a.labelOf) {
			first = e.Time
		}
	}
	return first
}

func (a *aggregator) observe(e Event) {
	if !a.filter.MatchWith(e, a.labelOf) {
		return
	}
	s := a.stats
	if e.Time.After(s.Last) {
		s.Last = e.Time
	}
	inRange := a.inPeriod(e.Time)
	age := a.now.Sub(e.Time)
	inPrevious := a.hasPrev && !e.Time.Before(a.prevLo) && !e.Time.After(a.prevHi)
	if !inRange && age >= recentWindow && !inPrevious {
		return
	}
	cost, priced := a.pricer.Cost(e)
	if priced == PricedNone {
		cost = 0
	}
	if inPrevious {
		s.Previous += cost
		s.PreviousPartial = s.PreviousPartial || priced == PricedNone
	}
	if age >= 0 && age < recentWindow {
		a.recent(e, cost, age)
	}
	if inRange {
		a.accumulate(e, cost, priced)
	}
}

func (a *aggregator) recent(e Event, cost float64, age time.Duration) {
	a.stats.Minutes[59-int(age/time.Minute)] += e.Tokens()
	if age < burnWindow {
		a.burn += cost
	}
	if age < rateWindow {
		a.rate += float64(e.Tokens())
		a.live[sessionKey{e.Harness, e.Session}] = true
	}
}

func (a *aggregator) accumulate(e Event, cost float64, priced Priced) {
	s := a.stats
	s.addModel(e, cost, priced)
	s.Providers[e.Provider] = s.Providers[e.Provider].add(e, cost, priced)
	s.Accounts[e.Account] = s.Accounts[e.Account].addWithProvider(e, cost, priced)
	if e.Account == "" {
		s.Unassigned[e.Provider] = s.Unassigned[e.Provider].add(e, cost, priced)
	}
	hk := HarnessKey{e.Harness, e.Surface}
	s.Harnesses[hk] = s.Harnesses[hk].add(e, cost, priced)
	s.Projects[e.Project] = s.Projects[e.Project].add(e, cost, priced)
	s.Total = s.Total.add(e, cost, priced)
	a.session(e, cost, priced)
	if priced == PricedNone {
		s.UnpricedTokens += e.Tokens()
		return
	}
	start := a.trend.start
	if e.Time.Before(start) {
		return
	}
	if bucket := int(e.Time.Sub(start) / a.trend.width); bucket < len(a.series) {
		a.series[bucket] += cost
	}
}

func (a *aggregator) session(e Event, cost float64, priced Priced) {
	key := sessionKey{e.Harness, e.Session}
	acc := a.sessions[key]
	if acc == nil {
		acc = &sessionAccumulator{models: map[string]float64{}, row: SessionRow{
			ID: e.Session, Harness: e.Harness, Surface: e.Surface, Account: e.Account, Project: e.Project, First: e.Time,
		}}
		a.sessions[key] = acc
	} else if acc.row.Account != e.Account {
		acc.row.Account = ""
	}
	if e.Time.Before(acc.row.First) {
		acc.row.First = e.Time
	}
	acc.row.Row = acc.row.Row.addWithProvider(e, cost, priced)
	acc.models[e.Model] += cost
}

func (r Row) addWithProvider(e Event, cost float64, priced Priced) Row {
	if r.Requests == 0 {
		r.Provider = e.Provider
	} else if r.Provider != e.Provider {
		r.Provider = ""
	}
	return r.add(e, cost, priced)
}

// add returns the row with one event added; cost is 0 for an unpriced one.
func (r Row) add(e Event, cost float64, priced Priced) Row {
	// A mixed row retains the least precise price basis, in any event order.
	if r.Requests == 0 || r.Priced == PricedNone || priced == PricedApprox || (priced == PricedRecorded && r.Priced != PricedApprox) {
		r.Priced = priced
	}
	if priced == PricedNone {
		r.UnpricedRequests++
	}
	r.Input += e.Input
	r.Output += e.Output
	r.CacheRead += e.CacheRead
	r.CacheWrite += e.CacheWrite + e.CacheWrite1h
	r.Reasoning += e.Reasoning
	r.Requests++
	r.Cost += cost
	switch e.Billing {
	case BillingMetered:
		r.Metered += cost
	case BillingSubscription:
		r.Subscription += cost
	}
	if e.Subagent {
		r.SubagentRequests++
		r.SubagentCost += cost
	}
	context := e.Context()
	r.MaxContext = max(r.MaxContext, context)
	r.ContextSum += context
	if e.Time.After(r.Last) {
		r.Last = e.Time
	}
	return r
}

// finish orders sessions and applies the filter's row thresholds.
func (a *aggregator) finish() {
	s, f := a.stats, a.filter
	seen := make(map[string]int, len(a.sessions))
	for _, acc := range a.sessions {
		best, bestCost := "", -1.0
		for model, cost := range acc.models {
			if cost > bestCost || cost == bestCost && model < best {
				best, bestCost = model, cost
			}
		}
		acc.row.Model = best
		if f.KeepRow(acc.row.Row) {
			if i, found := seen[acc.row.ID]; found {
				s.Sessions[i].SharedID, acc.row.SharedID = true, true
			} else {
				seen[acc.row.ID] = len(s.Sessions)
			}
			s.Sessions = append(s.Sessions, acc.row)
		}
	}
	sort.Slice(s.Sessions, func(i, j int) bool {
		x, y := s.Sessions[i], s.Sessions[j]
		if x.Cost != y.Cost {
			return x.Cost > y.Cost
		}
		if !x.Last.Equal(y.Last) {
			return x.Last.After(y.Last)
		}
		if x.ID != y.ID {
			return x.ID < y.ID
		}
		return x.Harness < y.Harness
	})
	keepRows(s.Models, f)
	for _, rows := range s.modelSplits {
		keepRows(rows, f)
	}
	keepRows(s.Providers, f)
	keepRows(s.Accounts, f)
	keepRows(s.Unassigned, f)
	keepRows(s.Harnesses, f)
	keepRows(s.Projects, f)
}

func keepRows[K comparable](rows map[K]Row, f Filter) {
	for key, row := range rows {
		if !f.KeepRow(row) {
			delete(rows, key)
		}
	}
}

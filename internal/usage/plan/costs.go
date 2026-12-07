package plan

import (
	"math"
	"sort"
	"time"

	"agenttricks/internal/usage"
)

// costs is one account's requests priced at API rates, for summing over any
// stretch of time.
type costs struct {
	times []int64 // Unix nanoseconds, ascending
	sums  []float64
}

// stamp is t as an ordinal that sorts before every real time when t is unset.
func stamp(t time.Time) int64 {
	if t.IsZero() {
		return math.MinInt64
	}
	return t.UnixNano()
}

// newCosts prices the events that include accepts. Requests with no price are
// left out, as a figure that is too low is better than a guess.
func newCosts(events []usage.Event, pricer usage.Pricer, include func(usage.Event) bool) *costs {
	type point struct {
		at   int64
		cost float64
	}
	var points []point
	for _, e := range events {
		if !include(e) {
			continue
		}
		if cost, priced := pricer.Cost(e); priced != usage.PricedNone {
			points = append(points, point{stamp(e.Time), cost})
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i].at < points[j].at })
	c := &costs{times: make([]int64, len(points)), sums: make([]float64, len(points)+1)}
	for i, p := range points {
		c.times[i] = p.at
		c.sums[i+1] = c.sums[i] + p.cost
	}
	return c
}

// between is the spend from lo to hi inclusive.
func (c *costs) between(lo, hi time.Time) float64 {
	from := sort.Search(len(c.times), func(i int) bool { return c.times[i] >= stamp(lo) })
	to := sort.Search(len(c.times), func(i int) bool { return c.times[i] > stamp(hi) })
	if to < from {
		return 0
	}
	return c.sums[to] - c.sums[from]
}

// startedBefore reports whether any request is older than t.
func (c *costs) startedBefore(t time.Time) bool { return len(c.times) > 0 && c.times[0] < stamp(t) }

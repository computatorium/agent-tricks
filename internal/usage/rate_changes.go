package usage

import (
	"strings"
	"time"

	"agenttricks/internal/provider"
	"agenttricks/internal/ratings"
)

type rateSet struct {
	rates                                     Rates
	estimateRead, estimateWrite, estimateHour bool
}

type priceChange struct {
	from       int64
	start, end *int
	set        rateSet
}

func newEntry(row ratings.Price) *entry {
	e := &entry{
		provider: strings.ToLower(row.Provider), direct: !strings.Contains(row.ID, "/"),
		date: row.Date, id: strings.ToLower(row.ID),
	}
	schedule, err := row.Schedule()
	if err != nil || row.Input == nil || row.Output == nil {
		e.unpriced = true
		return e
	}
	info, _ := provider.Lookup(row.Provider)
	e.base = tokenRates(schedule.Base, ratings.TextRates{}, info.CacheWriteHourFactor)
	for _, c := range schedule.Changes {
		e.changes = append(e.changes, priceChange{
			from: c.MinPrompt, start: c.Start, end: c.End,
			set: tokenRates(schedule.Base, c.Rates, info.CacheWriteHourFactor),
		})
	}
	return e
}

func tokenRates(base, change ratings.TextRates, hourFactor float64) rateSet {
	input, output := valueOr(change.Input, *base.Input), valueOr(change.Output, *base.Output)
	read := valueOr(change.Read, valueOr(base.Read, input))
	write := valueOr(change.Write, valueOr(base.Write, input))
	hour := valueOr(change.Hour, valueOr(base.Hour, write))
	noHour := change.Hour == nil && base.Hour == nil
	noWrite := change.Write == nil && base.Write == nil
	if noHour && !noWrite && hourFactor > 0 {
		hour = input * hourFactor
		noHour = false
	}
	return rateSet{
		rates:        perToken(input, output, read, write, hour),
		estimateRead: change.Read == nil && base.Read == nil, estimateWrite: noWrite, estimateHour: noHour,
	}
}

func (c priceChange) active(at time.Time) bool {
	if c.start == nil {
		return true
	}
	if at.IsZero() {
		return false
	}
	at = at.UTC()
	hhmm := at.Hour()*100 + at.Minute()
	if *c.start > *c.end {
		return hhmm >= *c.start || hhmm < *c.end
	}
	return hhmm >= *c.start && hhmm < *c.end
}

func (e *entry) forEvent(event Event) (Rates, bool) {
	set := e.base
	var threshold int64
	missingTime := false
	for _, c := range e.changes {
		if event.Context() < c.from || threshold > c.from {
			continue
		}
		if c.start != nil && event.Time.IsZero() {
			missingTime = true
		}
		if c.active(event.Time) {
			set, threshold = c.set, c.from
		}
	}
	approx := missingTime || set.estimateRead && event.CacheRead > 0 ||
		set.estimateWrite && event.CacheWrite > 0 || set.estimateHour && event.CacheWrite1h > 0
	return set.rates, approx
}

package usage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"agenttricks/internal/filelock"
)

const fullPercent = 100

// periodBounds is the calendar period containing now, in now's time zone: a
// day, an ISO week (Monday first) or a month.
func periodBounds(period BudgetPeriod, now time.Time) (start, end time.Time) {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch period {
	case BudgetWeekly:
		start = midnight.AddDate(0, 0, -(int(now.Weekday())+6)%7)
		return start, start.AddDate(0, 0, 7)
	case BudgetMonthly:
		start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		return start, start.AddDate(0, 1, 0)
	}
	return midnight, midnight.AddDate(0, 0, 1)
}

// basisCost is what a request adds to a budget: metered cost for a paid
// basis, every request at API prices for a value basis.
func basisCost(basis BudgetBasis, e Event, cost float64) float64 {
	if basis == BudgetValue || e.Billing == BillingMetered {
		return cost
	}
	return 0
}

// budgetLevel says how close spent is to a limit.
func budgetLevel(spent, limit float64, warnPercent int) BudgetLevel {
	switch {
	case spent >= limit:
		return BudgetExceeded
	case warnPercent > 0 && spent*fullPercent >= limit*float64(warnPercent):
		return BudgetWarn
	}
	return BudgetOK
}

// BudgetStatuses reports each configured budget against spend so far, in
// BudgetPeriods order. The forecast carries the spend so far forward in a
// straight line to the period's end.
func BudgetStatuses(events []Event, pricer Pricer, cfg BudgetConfig, now time.Time) []BudgetStatus {
	var statuses []BudgetStatus
	starts := map[BudgetPeriod]time.Time{}
	earliest := now
	for _, period := range BudgetPeriods() {
		if cfg.Limits[period] > 0 {
			starts[period], _ = periodBounds(period, now)
			earliest = minTime(earliest, starts[period])
		}
	}
	if len(starts) == 0 {
		return nil
	}
	spent := map[BudgetPeriod]float64{}
	for _, e := range events {
		if e.Time.Before(earliest) || e.Time.After(now) {
			continue
		}
		cost, priced := pricer.Cost(e)
		if priced == PricedNone {
			continue
		}
		cost = basisCost(cfg.Basis, e, cost)
		for period, start := range starts {
			if !e.Time.Before(start) {
				spent[period] += cost
			}
		}
	}
	for _, period := range BudgetPeriods() {
		limit := cfg.Limits[period]
		if limit <= 0 {
			continue
		}
		start, end := periodBounds(period, now)
		statuses = append(statuses, BudgetStatus{
			Period: period, Limit: limit, Spent: spent[period], Ends: end,
			Forecast: straightLine(spent[period], now.Sub(start), end.Sub(start)),
			Level:    budgetLevel(spent[period], limit, cfg.WarnPercent),
		})
	}
	return statuses
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// straightLine projects spend over elapsed time to the whole span.
func straightLine(spent float64, elapsed, span time.Duration) float64 {
	if elapsed <= 0 {
		return spent
	}
	return spent * float64(span) / float64(elapsed)
}

// alertEntry records which thresholds of one budget's current period have
// already raised a notification.
type alertEntry struct {
	Start    string `json:"start"` // the period's first day
	Percents []int  `json:"percents"`
}

// alertLedger is the content of the seen-alerts file.
type alertLedger map[BudgetPeriod]alertEntry

// newAlerts finds the thresholds of statuses crossed for the first time in
// their period and returns the ledger with them recorded. The ledger is not
// modified.
func newAlerts(statuses []BudgetStatus, warnPercent int, ledger alertLedger) ([]BudgetAlert, alertLedger) {
	updated := alertLedger{}
	for period, entry := range ledger {
		updated[period] = entry
	}
	var alerts []BudgetAlert
	for _, status := range statuses {
		start := periodStartOf(status)
		entry := updated[status.Period]
		if entry.Start != start {
			entry = alertEntry{Start: start}
		}
		for _, percent := range thresholds(warnPercent) {
			if status.Spent*fullPercent >= status.Limit*float64(percent) && !hasPercent(entry.Percents, percent) {
				alerts = append(alerts, BudgetAlert{Status: status, Percent: percent})
				entry.Percents = append(append([]int(nil), entry.Percents...), percent)
			}
		}
		updated[status.Period] = entry
	}
	return alerts, updated
}

// periodStartOf names the period a status describes by its first day. Ends is
// the first instant after the period, so the instant before it lies inside.
func periodStartOf(status BudgetStatus) string {
	start, _ := periodBounds(status.Period, status.Ends.Add(-time.Nanosecond))
	return start.Format(time.DateOnly)
}

func thresholds(warnPercent int) []int {
	if warnPercent <= 0 || warnPercent >= fullPercent {
		return []int{fullPercent}
	}
	return []int{warnPercent, fullPercent}
}

func hasPercent(list []int, want int) bool {
	for _, have := range list {
		if have == want {
			return true
		}
	}
	return false
}

// BudgetAlerts returns each threshold (warnPercent and 100) that statuses show
// crossed for the first time in its period, and remembers it in the file at
// seenPath (usually CacheDir()/SeenCacheName) so each raises one notification
// even across processes. The file is replaced atomically under a lock.
func BudgetAlerts(statuses []BudgetStatus, warnPercent int, seenPath string) ([]BudgetAlert, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	// Nothing new is the common case: answer it without creating or locking anything.
	ledger, err := readLedger(seenPath)
	if err != nil {
		return nil, err
	}
	if alerts, _ := newAlerts(statuses, warnPercent, ledger); len(alerts) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(seenPath), 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", filepath.Dir(seenPath), err)
	}
	lock, err := filelock.Acquire(seenPath + ".lock")
	switch {
	case err == nil:
		defer lock.Close() // closing releases the lock; the lock file is a cache file Clean removes
	case !errors.Is(err, errors.ErrUnsupported):
		return nil, fmt.Errorf("lock %s: %w", seenPath, err)
	}
	// Without lock support the file is still replaced atomically; at worst two
	// processes both notify once. Read again under the lock: another process
	// may have raised the alert meanwhile.
	if ledger, err = readLedger(seenPath); err != nil {
		return nil, err
	}
	alerts, updated := newAlerts(statuses, warnPercent, ledger)
	if len(alerts) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(updated)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", seenPath, err)
	}
	if err := WriteCache(seenPath, data); err != nil {
		return nil, err
	}
	return alerts, nil
}

// readLedger reads the seen-alerts file; a missing or damaged file is an empty
// ledger, which can at worst repeat one notification.
func readLedger(path string) (alertLedger, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return alertLedger{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var ledger alertLedger
	if json.Unmarshal(data, &ledger) != nil || ledger == nil {
		return alertLedger{}, nil
	}
	return ledger, nil
}

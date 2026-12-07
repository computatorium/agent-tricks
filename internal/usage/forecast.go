package usage

import "time"

const forecastDays = 7

// ComputeForecast projects the calendar month's spend on the budget basis: what
// has been spent so far, plus the last seven days' mean daily spend for the
// days that remain.
func ComputeForecast(events []Event, pricer Pricer, basis BudgetBasis, now time.Time) Forecast {
	start, end := periodBounds(BudgetMonthly, now)
	recentStart := now.AddDate(0, 0, -forecastDays)
	f := Forecast{Month: end, Basis: basis}
	for _, e := range events {
		if e.Time.After(now) || e.Time.Before(start) && e.Time.Before(recentStart) {
			continue
		}
		cost, priced := pricer.Cost(e)
		if priced == PricedNone {
			continue
		}
		f.HasHistory = true
		cost = basisCost(basis, e, cost)
		if !e.Time.Before(start) {
			f.MonthToDate += cost
		}
		if !e.Time.Before(recentStart) {
			f.DailyMean += cost
		}
	}
	f.DailyMean /= forecastDays
	remaining := end.Sub(now).Hours() / hoursPerDay
	f.MonthEnd = f.MonthToDate + f.DailyMean*remaining
	return f
}

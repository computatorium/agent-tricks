package usage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestPeriodBounds(t *testing.T) {
	wednesday := time.Date(2026, 11, 18, 15, 30, 0, 0, time.Local)
	sunday := time.Date(2026, 11, 22, 23, 0, 0, 0, time.Local)
	for _, test := range []struct {
		period     BudgetPeriod
		now        time.Time
		start, end time.Time
	}{
		{BudgetDaily, wednesday, time.Date(2026, 11, 18, 0, 0, 0, 0, time.Local), time.Date(2026, 11, 19, 0, 0, 0, 0, time.Local)},
		{BudgetWeekly, wednesday, time.Date(2026, 11, 16, 0, 0, 0, 0, time.Local), time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local)},
		{BudgetWeekly, sunday, time.Date(2026, 11, 16, 0, 0, 0, 0, time.Local), time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local)},
		{BudgetMonthly, wednesday, time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local), time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)},
	} {
		start, end := periodBounds(test.period, test.now)
		if !start.Equal(test.start) || !end.Equal(test.end) {
			t.Errorf("%s at %v: %v..%v", test.period, test.now, start, end)
		}
	}
}

func budgetEvents(now time.Time) []Event {
	return []Event{
		{Time: now.Add(-time.Hour), Billing: BillingMetered, Model: "claude-x", Input: 10},
		{Time: now.Add(-time.Hour), Billing: BillingSubscription, Model: "claude-x", Input: 100},
		{Time: now.AddDate(0, 0, -2), Billing: BillingMetered, Model: "claude-x", Input: 1000}, // earlier this week
		{Time: now.AddDate(0, -1, 0), Billing: BillingMetered, Model: "claude-x", Input: 5000}, // last month
	}
}

func TestBudgetStatuses(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local)
	pricer := NewPricer(pricingTable(), now, time.Hour)
	cfg := BudgetConfig{Limits: map[BudgetPeriod]float64{BudgetDaily: 20, BudgetWeekly: 1000, BudgetMonthly: 10000}, WarnPercent: 80, Basis: BudgetPaid}
	statuses := BudgetStatuses(budgetEvents(now), pricer, cfg, now)
	if len(statuses) != 3 {
		t.Fatalf("%+v", statuses)
	}
	daily, weekly, monthly := statuses[0], statuses[1], statuses[2]
	if daily.Period != BudgetDaily || !near(daily.Spent, 10) || daily.Level != BudgetOK || !near(daily.Forecast, 20) {
		t.Errorf("daily %+v", daily)
	}
	if !near(weekly.Spent, 1010) || weekly.Level != BudgetExceeded {
		t.Errorf("weekly %+v", weekly)
	}
	if !near(monthly.Spent, 1010) || monthly.Level != BudgetOK || !monthly.Ends.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("monthly %+v", monthly)
	}
	// The straight line: 1010 spent in the 17.5 days so far of the month.
	start, end := periodBounds(BudgetMonthly, now)
	if !near(monthly.Forecast, 1010*float64(end.Sub(start))/float64(now.Sub(start))) {
		t.Errorf("forecast %v", monthly.Forecast)
	}
	cfg.Basis = BudgetValue
	if value := BudgetStatuses(budgetEvents(now), pricer, cfg, now); !near(value[0].Spent, 110) {
		t.Errorf("value basis daily %+v", value[0])
	}
	cfg.Limits = map[BudgetPeriod]float64{BudgetDaily: 11}
	if warn := BudgetStatuses(budgetEvents(now), pricer, BudgetConfig{Limits: cfg.Limits, WarnPercent: 80, Basis: BudgetPaid}, now); warn[0].Level != BudgetWarn {
		t.Errorf("10 of 11 should warn: %+v", warn[0])
	}
	if none := BudgetStatuses(budgetEvents(now), pricer, BudgetConfig{}, now); len(none) != 0 {
		t.Errorf("no limits, no statuses: %+v", none)
	}
}

func statusAt(period BudgetPeriod, ends time.Time, spent, limit float64) BudgetStatus {
	return BudgetStatus{Period: period, Limit: limit, Spent: spent, Ends: ends}
}

func TestBudgetAlertsRaiseEachThresholdOncePerPeriod(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage", SeenCacheName)
	today := time.Date(2026, 11, 19, 0, 0, 0, 0, time.Local) // end of the day 18th
	percents := func(alerts []BudgetAlert) []int {
		var out []int
		for _, a := range alerts {
			out = append(out, a.Percent)
		}
		return out
	}
	steps := []struct {
		name    string
		status  BudgetStatus
		warn    int
		want    []int
		written bool
	}{
		{"below the warning", statusAt(BudgetDaily, today, 5, 10), 80, nil, false},
		{"warning crossed", statusAt(BudgetDaily, today, 8, 10), 80, []int{80}, true},
		{"warning not repeated", statusAt(BudgetDaily, today, 9, 10), 80, nil, true},
		{"limit crossed", statusAt(BudgetDaily, today, 10, 10), 80, []int{100}, true},
		{"limit not repeated", statusAt(BudgetDaily, today, 50, 10), 80, nil, true},
		{"next day starts over", statusAt(BudgetDaily, today.AddDate(0, 0, 1), 100, 10), 80, []int{80, 100}, true},
		{"another period is separate", statusAt(BudgetMonthly, time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local), 100, 10), 80, []int{80, 100}, true},
		{"no warning threshold", statusAt(BudgetWeekly, time.Date(2026, 11, 23, 0, 0, 0, 0, time.Local), 100, 10), 0, []int{100}, true},
	}
	for _, step := range steps {
		alerts, err := BudgetAlerts([]BudgetStatus{step.status}, step.warn, path)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := percents(alerts); !reflect.DeepEqual(got, step.want) {
			t.Errorf("%s: alerts %v, want %v", step.name, got, step.want)
		}
		_, statErr := os.Stat(path)
		if (statErr == nil) != step.written {
			t.Errorf("%s: file exists = %v, want %v", step.name, statErr == nil, step.written)
		}
	}
}

func TestBudgetAlertsSurviveDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), SeenCacheName)
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	status := statusAt(BudgetDaily, time.Date(2026, 11, 19, 0, 0, 0, 0, time.Local), 10, 10)
	alerts, err := BudgetAlerts([]BudgetStatus{status}, 0, path)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("%v %v", alerts, err)
	}
	if again, _ := BudgetAlerts([]BudgetStatus{status}, 0, path); len(again) != 0 {
		t.Errorf("repeated: %v", again)
	}
}

func TestForecast(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local)
	pricer := NewPricer(pricingTable(), now, time.Hour)
	events := []Event{
		{Time: now.AddDate(0, 0, -17), Billing: BillingMetered, Model: "claude-x", Input: 1000}, // 1 Nov: month to date, not in the last 7 days
		{Time: now.AddDate(0, 0, -3), Billing: BillingMetered, Model: "claude-x", Input: 70},
		{Time: now.Add(-time.Hour), Billing: BillingSubscription, Model: "claude-x", Input: 700},
	}
	paid := ComputeForecast(events, pricer, BudgetPaid, now)
	// Month to date 1070; the last week 70, so 10 a day for the days left.
	_, end := periodBounds(BudgetMonthly, now)
	if !near(paid.MonthToDate, 1070) || !near(paid.DailyMean, 10) || !near(paid.MonthEnd, 1070+10*end.Sub(now).Hours()/24) ||
		!paid.Month.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)) {
		t.Errorf("paid %+v", paid)
	}
	if value := ComputeForecast(events, pricer, BudgetValue, now); !near(value.MonthToDate, 1770) || !near(value.DailyMean, 110) {
		t.Errorf("value %+v", value)
	}
}

func TestDisabledBudgetsSkipUsageAndLedger(t *testing.T) {
	e := NewEngine(EngineOptions{UseCache: true, Budgets: BudgetConfig{Limits: map[BudgetPeriod]float64{BudgetWeekly: 0}}})
	if alerts := e.Alerts(); len(alerts) != 0 {
		t.Fatal(alerts)
	}
	// A directory cannot be read as a ledger. An empty budget list never opens it.
	if _, err := BudgetAlerts(nil, 80, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

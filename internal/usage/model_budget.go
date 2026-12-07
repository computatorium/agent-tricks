package usage

import "time"

// BudgetPeriod is the span a budget covers.
type BudgetPeriod string

const (
	BudgetDaily   BudgetPeriod = "daily"
	BudgetWeekly  BudgetPeriod = "weekly"
	BudgetMonthly BudgetPeriod = "monthly"
)

// BudgetPeriods lists every BudgetPeriod.
func BudgetPeriods() []BudgetPeriod { return []BudgetPeriod{BudgetDaily, BudgetWeekly, BudgetMonthly} }

// BudgetBasis is what a budget counts.
type BudgetBasis string

const (
	BudgetPaid  BudgetBasis = "paid"  // metered cost only
	BudgetValue BudgetBasis = "value" // every request at API prices
)

// BudgetBases lists every BudgetBasis.
func BudgetBases() []BudgetBasis { return []BudgetBasis{BudgetPaid, BudgetValue} }

// BudgetConfig is the usage.budget.* settings in typed form.
type BudgetConfig struct {
	Limits      map[BudgetPeriod]float64 // dollars; absent or 0 means no budget
	WarnPercent int                      // notify at this share of a budget, and again at 100
	Basis       BudgetBasis
}

// BudgetStatus is one budget against spend so far.
type BudgetStatus struct {
	Period   BudgetPeriod
	Limit    float64
	Spent    float64
	Forecast float64 // spend expected by the end of the period at the rate so far
	Ends     time.Time
	Level    BudgetLevel
}

// BudgetLevel is how close spend is to a budget.
type BudgetLevel string

const (
	BudgetOK       BudgetLevel = "ok"
	BudgetWarn     BudgetLevel = "warn"     // past WarnPercent
	BudgetExceeded BudgetLevel = "exceeded" // past 100%
)

// BudgetLevels lists every BudgetLevel.
func BudgetLevels() []BudgetLevel { return []BudgetLevel{BudgetOK, BudgetWarn, BudgetExceeded} }

// BudgetAlert is a budget threshold crossed for the first time in its period;
// the caller raises one notification for each.
type BudgetAlert struct {
	Status  BudgetStatus
	Percent int // the threshold crossed: WarnPercent or 100
}

// Forecast projects spend forward at the recent rate.
type Forecast struct {
	Basis       BudgetBasis // global budget basis used for the estimate
	HasHistory  bool        // includes known zero-cost usage in the forecast span
	MonthToDate float64     // spend so far this calendar month on the budget basis
	MonthEnd    float64     // expected by the end of the month
	Month       time.Time   // the end of the month
	DailyMean   float64     // mean spend per day over the last 7 days
}

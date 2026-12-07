package usage

import "time"

// ForecastConfidence describes the support for a limit estimate. It is based
// on observation count, recency and agreement, not a calibrated probability.
type ForecastConfidence string

const (
	ForecastLow    ForecastConfidence = "low"
	ForecastMedium ForecastConfidence = "medium"
	ForecastHigh   ForecastConfidence = "high"
)

type ForecastBasis string

const (
	ForecastObserved ForecastBasis = "observed-rate"
)

// ExhaustionForecast estimates use if the observed patterns continue.
type ExhaustionForecast struct {
	ProjectedUsed float64            `json:"projected_used"`
	ExhaustsAt    *time.Time         `json:"exhausts_at"`
	Confidence    ForecastConfidence `json:"confidence"`
	Samples       int                `json:"samples"` // distinct observation intervals
	Basis         ForecastBasis      `json:"basis"`
	ObservedAt    time.Time          `json:"observed_at"`
}

// GiftedReset is an early reset the user observed for one account and quota.
type GiftedReset struct {
	Account string    `json:"account"`
	Window  string    `json:"window"`
	At      time.Time `json:"at"`
}

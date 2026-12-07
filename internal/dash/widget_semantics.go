package dash

import (
	"time"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// WidgetTarget keeps the selection key independent of its human-readable label.
type WidgetTarget struct {
	Dimension usage.Dimension `json:"dimension"`
	Value     string          `json:"value"`
}

func widgetTarget(dimension usage.Dimension, key string) *WidgetTarget {
	if key == "" {
		return nil
	}
	return &WidgetTarget{dimension, key}
}

// WidgetQuota exposes observations and forecasts independently so an observed
// value and a projected value cannot be presented on the same scale by mistake.
type WidgetQuota struct {
	Account  string                    `json:"account"`
	Window   string                    `json:"window"`
	Reading  usage.ReadingState        `json:"reading,omitempty"`
	Used     float64                   `json:"used"`
	Reset    time.Time                 `json:"reset,omitzero"`
	Observed time.Time                 `json:"observed,omitzero"`
	Pending  *time.Time                `json:"pending,omitempty"`
	LastGift *time.Time                `json:"last_gift,omitempty"`
	Forecast *usage.ExhaustionForecast `json:"forecast,omitempty"`
}

func widgetQuota(account string, state usage.ReadingState, w usage.Window) *WidgetQuota {
	return &WidgetQuota{Account: report.Clean(account), Window: report.Clean(w.Label), Reading: state,
		Used: w.Used, Reset: w.Resets, Observed: w.ObservedAt, Pending: w.GiftedReset,
		LastGift: w.LastGiftedReset, Forecast: w.Exhaustion}
}

// Work and budget rows carry the original fields for browser controls.
type WidgetWork struct {
	Task    string    `json:"task,omitempty"`
	Project string    `json:"project,omitempty"`
	State   string    `json:"state"`
	Since   time.Time `json:"since,omitzero"`
}

type WidgetBudget struct {
	Spent    float64   `json:"spent"`
	Limit    float64   `json:"limit"`
	Forecast float64   `json:"forecast"`
	End      time.Time `json:"end,omitzero"`
}

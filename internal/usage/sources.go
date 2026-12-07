package usage

import (
	"context"
	"time"
)

// EventSource is the parsed harness logs. logs.Store implements it.
type EventSource interface {
	// Scan reads new and changed files and forgets deleted ones. progress, if
	// not nil, receives the fraction of pending bytes read so far. changed
	// reports whether the events or limit records differ from before.
	Scan(ctx context.Context, progress func(fraction float64)) (changed bool, err error)
	// Events returns every event without duplicates. The slice is shared and
	// must not be modified; it is replaced, not mutated, when Scan changes it.
	Events() []Event
	// Generation increases whenever Scan reports a change.
	Generation() uint64
	// LimitSamples returns limit windows the logs recorded, oldest first.
	LimitSamples() []LimitSample
	// LimitHits returns requests that plan limits rejected, oldest first, once per window.
	LimitHits() []LimitHit
	// Harnesses reports what was found for every known harness.
	Harnesses() []HarnessStatus
	// Save writes the usage cache if anything changed since the last save.
	Save() error
}

// AccountSource is the logins and API keys ax can see and what their
// providers say about them. account.Tracker implements it.
type AccountSource interface {
	// Poll queries each account's endpoints unless offline or polled within
	// the poll interval. It never returns an error: failures land in each
	// account's Reading.
	Poll(ctx context.Context, now time.Time)
	// Accounts returns every account with its latest reading.
	Accounts() []Account
	// Resolve names the account behind requests a harness made from one data
	// directory to one provider. An empty key means the account is unidentified.
	// BillingUnknown means the payment method is uncertain.
	Resolve(harness, root, provider string) (key string, billing Billing)
	// Version increases whenever Accounts would return something different.
	Version() uint64
	// History returns limit readings kept across runs for providers whose
	// harness keeps only the latest, oldest first.
	History() []LimitSample
	// Catalogs returns the published subscription tiers of every provider that has them.
	Catalogs() []PlanCatalog
}

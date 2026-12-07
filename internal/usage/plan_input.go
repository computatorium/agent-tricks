package usage

import "time"

// PlanInput is everything plan analysis reads. Package plan builds Plans from
// it; the engine fills it, because this package cannot import plan.
type PlanInput struct {
	Events       []Event       // every event, with Account and Billing filled in
	Pricer       Pricer        // prices events at API rates
	Accounts     []Account     // subscription accounts become plans
	Samples      []LimitSample // limit windows the harness logs recorded
	History      []LimitSample // readings kept across runs
	Hits         []LimitHit    // requests plan limits rejected
	GiftedResets []GiftedReset
	Catalogs     []PlanCatalog // published tiers
	Now          time.Time
}

// Package usage reports token use and spend across harnesses and providers
// (CLAUDE.md R13). This package holds the shared data model, pricing,
// aggregation, filters and the engine; subpackages read harness logs (logs),
// query accounts (account), describe providers (provider), analyse
// subscription plans (plan) and print reports (report).
package usage

import (
	"strings"

	"agenttricks/internal/enum"
)

// Range is the period a report covers. 7d and 30d are calendar days in local
// time ending today.
type Range string

const (
	RangeToday Range = "today"
	Range7d    Range = "7d"
	Range30d   Range = "30d"
	RangeAll   Range = "all"
)

// Ranges lists every Range in display order.
func Ranges() []Range { return []Range{RangeToday, Range7d, Range30d, RangeAll} }

// ParseRange parses a range, accepting 1d and day for today, week for 7d and
// month for 30d.
func ParseRange(text string) (Range, error) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "1d", "day":
		return RangeToday, nil
	case "week":
		return Range7d, nil
	case "month":
		return Range30d, nil
	}
	return enum.Parse("range", text, Ranges())
}

// Days is the length of a range in days; 0 for RangeAll.
func (r Range) Days() int {
	switch r {
	case RangeToday:
		return 1
	case Range7d:
		return 7
	case Range30d:
		return 30
	}
	return 0
}

// Priced says how a cost was found, best first.
type Priced string

const (
	PricedExact    Priced = "exact"    // the model's own list price
	PricedApprox   Priced = "approx"   // a related model, tier or cache rate
	PricedRecorded Priced = "recorded" // the cost the harness logged
	PricedNone     Priced = "none"     // no price: tokens counted, not costed
)

// PricedKinds lists every Priced value, best first.
func PricedKinds() []Priced {
	return []Priced{PricedExact, PricedApprox, PricedRecorded, PricedNone}
}

// Billing says who pays for a request.
type Billing string

const (
	BillingSubscription Billing = "subscription" // covered by a flat-fee plan; its cost is API-price value, not money paid
	BillingMetered      Billing = "metered"      // billed per token to an API key or credit balance: money paid
	BillingFree         Billing = "free"         // a free tier or local model
	BillingUnknown      Billing = "unknown"
)

// Billings lists every Billing value.
func Billings() []Billing {
	return []Billing{BillingSubscription, BillingMetered, BillingFree, BillingUnknown}
}

// ParseBilling parses a billing kind.
func ParseBilling(text string) (Billing, error) { return enum.Parse("billing", text, Billings()) }

// Surface is how a harness was used.
type Surface string

const (
	SurfaceCLI     Surface = "cli"
	SurfaceIDE     Surface = "ide"
	SurfaceDesktop Surface = "desktop"
	SurfaceSDK     Surface = "sdk"
	SurfaceExec    Surface = "exec"
	SurfaceRemote  Surface = "remote"
)

// Surfaces lists every Surface.
func Surfaces() []Surface {
	return []Surface{SurfaceCLI, SurfaceIDE, SurfaceDesktop, SurfaceSDK, SurfaceExec, SurfaceRemote}
}

// AccountKind separates flat-fee logins from metered API keys.
type AccountKind string

const (
	AccountSubscription AccountKind = "subscription"
	AccountAPI          AccountKind = "api"
)

// AccountKinds lists every AccountKind.
func AccountKinds() []AccountKind { return []AccountKind{AccountSubscription, AccountAPI} }

// ReadingState says how fresh an account reading is.
type ReadingState string

const (
	ReadingLive        ReadingState = "live"        // fetched from the provider this session
	ReadingLocal       ReadingState = "local"       // read from what a harness keeps on disk
	ReadingStale       ReadingState = "stale"       // the last query failed; an older reading is shown
	ReadingUnavailable ReadingState = "unavailable" // the query failed and nothing older is held
	ReadingOffline     ReadingState = "offline"     // --offline: nothing was queried
	ReadingLogsOnly    ReadingState = "logs-only"   // the provider has no verified endpoint; local logs only
)

// ReadingStates lists every ReadingState.
func ReadingStates() []ReadingState {
	return []ReadingState{ReadingLive, ReadingLocal, ReadingStale, ReadingUnavailable, ReadingOffline, ReadingLogsOnly}
}

// CreditKind is the sort of balance a Credit describes.
type CreditKind string

const (
	CreditUsage   CreditKind = "usage"   // pay-as-you-go spend beyond a plan's limits, with a monthly cap
	CreditPromo   CreditKind = "promo"   // a promotional grant
	CreditPrepaid CreditKind = "prepaid" // a balance bought in advance and drawn down by API use
	CreditGrant   CreditKind = "grant"   // credit included with a plan or granted by the provider, often expiring
)

// CreditKinds lists every CreditKind.
func CreditKinds() []CreditKind {
	return []CreditKind{CreditUsage, CreditPromo, CreditPrepaid, CreditGrant}
}

// Window labels shared by every producer and consumer of limit windows.
const (
	LabelFiveHour = "5-hour"
	LabelWeekly   = "weekly"

	SessionMinutes = 300
	WeekMinutes    = 10080
)

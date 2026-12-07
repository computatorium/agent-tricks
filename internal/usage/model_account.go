package usage

import "time"

// Window is one limit window of an account as last seen.
type Window struct {
	Label    string    `json:"label"`   // LabelFiveHour, LabelWeekly, or the model or quota a scoped limit covers
	Minutes  int       `json:"minutes"` // the window's length; 0 when the provider does not say
	Used     float64   `json:"used"`    // the fraction used; 0 once the window has reset
	Resets   time.Time `json:"-"`
	Pace     float64   `json:"-"` // the fraction that will be used by the reset at the rate so far; valid when HasPace
	HasPace  bool      `json:"-"`
	RunsOut  time.Time `json:"-"` // when it reaches 100% at that rate, if before the reset; zero otherwise
	Forecast float64   `json:"-"` // the fraction expected at the reset from recent burn; valid when HasForecast
	// HasForecast is set by the engine for windows whose usage it can project.
	HasForecast     bool                `json:"-"`
	ObservedAt      time.Time           `json:"-"` // when this window was observed
	Exhaustion      *ExhaustionForecast `json:"-"`
	GiftedReset     *time.Time          `json:"-"` // pending a newer observation
	LastGiftedReset *time.Time          `json:"-"` // most recent manual marker
}

// Credit is a balance attached to an account.
type Credit struct {
	Kind       CreditKind
	Unit       string // "USD", "CNY" or "credits"
	Enabled    bool   // valid when HasEnabled
	HasEnabled bool
	Used       float64 // spent in the current period; valid when HasUsed
	HasUsed    bool
	Limit      float64 // the period's cap or the grant's size; valid when HasLimit
	HasLimit   bool
	Balance    float64 // what is left; valid when HasBalance
	HasBalance bool
	Expires    time.Time // zero when it does not expire or the provider does not say
	Note       string
}

// CostReport is spend a provider's own billing endpoint reported for a period:
// money actually charged, as opposed to tokens priced by ax.
type CostReport struct {
	Start, End time.Time
	Amount     float64
	Currency   string // ISO 4217
	Label      string // what it covers, such as a workspace, project or line item; "" for the whole account
}

// Reading is what one query, or one local file, said about an account.
type Reading struct {
	State   ReadingState
	Seen    time.Time // when the figures were current; zero when there are none
	Error   string    // why a query failed, in words a user can act on; never contains a credential
	Windows []Window
	Credits []Credit
	Costs   []CostReport
	Notes   []string
}

// Account is one login or API key ax can see. Several accounts may share a
// provider: more than one config directory, key or organization.
type Account struct {
	Key      string      // stable ID used by Event.Account and filters, such as anthropic/max-1a2b; never derived from a secret's bytes in a reversible way
	Provider string      // provider ID
	Kind     AccountKind // subscription or api
	Label    string      // what a person would call it: an email, organization, key name or variable name
	Nickname string      // the name the user gave it with ax account; "" for an account ax does not manage
	Source   string      // where its credential lives, such as ~/.claude/.credentials.json or env OPENAI_ADMIN_KEY
	Harness  string      // the harness whose login this is; "" for a bare API key
	Plan     string      // the tier as the provider names it on disk or in its response, such as max or plus
	Reading  Reading
}

// Display is how listings name the account: the nickname with the label in
// parentheses, as in "work (a@x.com)", or whichever of the two exists.
func (a Account) Display() string {
	switch {
	case a.Nickname == "" || a.Nickname == a.Label:
		return a.Label
	case a.Label == "":
		return a.Nickname
	}
	return a.Nickname + " (" + a.Label + ")"
}

// LimitSample is one observation of a limit window, from a harness log or a
// kept account reading.
type LimitSample struct {
	Time        time.Time
	Provider    string
	Account     string
	Plan        string
	Label       string // quota scope; empty for older samples identified by duration
	Harness     string // source identity, resolved to Account when known
	Root        string
	Minutes     int
	UsedPercent float64
	Resets      time.Time
	Credits     []Credit // balances the log recorded with this observation, if any
}

// LimitHit is a request a plan limit rejected, reported once per window.
type LimitHit struct {
	Time     time.Time
	Provider string
	Account  string
	Kind     string // the limit as the harness names it, such as five_hour
	Minutes  int    // the window's length when Kind is recognised; WeekMinutes otherwise
	Resets   time.Time
}

// Citation records where a fact was checked and when.
type Citation struct {
	URL     string // the official page, or "local files" when the fact comes from inspecting a tool's own files
	Checked string // YYYY-MM-DD
}

// HarnessStatus is what ax can read from one harness.
type HarnessStatus struct {
	ID        string
	Name      string
	Binary    string   // the command that starts it; "" when it has none
	Installed bool     // Binary is on PATH or a data directory exists
	Login     []string // argv that signs in; nil when ax cannot start a sign-in
	Roots     []string // directories searched, with ~ for the home directory
	Files     int      // log files found
	Requests  int      // requests read, without duplicates
	Opaque    bool     // the harness log format has no readable token counts
	Note      string   // what is and is not readable, in one line
	Sources   []Citation
}

// Tier is one tier of a provider's subscription.
type Tier struct {
	Key       string  // what the harness calls it on disk; "" when unknown
	Name      string  // as the provider writes it
	Price     float64 // dollars per month in the US, billed monthly
	Weekly    float64 // weekly allowance as a multiple of the smallest paid tier; 0 when unpublished
	FiveHour  bool    // a five-hour limit applies as well as the weekly one
	APICredit float64 // dollars of API credit included each month
}

// PlanCatalog is a provider's subscription tiers as published.
type PlanCatalog struct {
	Provider string
	Name     string // the product, such as Claude or ChatGPT
	Harness  string // the harness whose usage counts against it
	Tiers    []Tier
	Notes    []string
	Sources  []Citation
}

// TierOption is another tier of the same provider compared with the current one.
type TierOption struct {
	Name        string  `json:"plan"`
	Price       float64 `json:"price"`
	Current     bool    `json:"current"`
	Multiple    float64 `json:"-"` // weekly allowance relative to the current tier's; 0 when unknown
	Basis       string  `json:"-"` // "published", "measured" or ""
	WeeklyValue float64 `json:"-"` // what a full week is worth at API prices; 0 when unknown
	Need        float64 `json:"-"` // fraction of its weekly allowance the busiest recent week would use; valid when HasNeed
	HasNeed     bool    `json:"-"`
	FiveHour    bool    `json:"five_hour_limit"`
	APICredit   float64 `json:"api_credit_per_month"`
	Verdict     string  `json:"-"`
	Good        bool    `json:"-"` // the change looks worth making; valid when HasGood
	HasGood     bool    `json:"-"`
}

// WeekShare is the fraction of a weekly limit used in one week.
type WeekShare struct {
	Used  float64
	Known bool
}

// Plan is a subscription and everything known about its use.
type Plan struct {
	Provider string
	Account  string // Account.Key
	Name     string // the product
	Tier     string // the tier's name, or what the harness calls it when it is not in the catalog
	Price    float64
	HasPrice bool
	State    ReadingState
	Seen     time.Time
	Windows  []Window
	Credits  []Credit

	APICredit     float64
	Weeks         []WeekShare // oldest first
	Estimated     bool        // some of Weeks was worked out from the usage logs
	Hits          map[string]int
	Spend         float64 // the harness's usage in the last 30 days at API prices
	WeeklyValue   float64 // what a full week of the allowance is worth at API prices; 0 when unknown
	MeasuredWeeks int
	Peak          float64 // the busiest recent week as a fraction of the weekly limit; valid when HasPeak
	HasPeak       bool
	Options       []TierOption
	Problem       string   // why the account's limits cannot be trusted; "" when they can
	Notes         []string // the catalog's and the reading's own notes, for the detail view and JSON
}

// HitCount is how many limit windows were exhausted.
func (p Plan) HitCount() int {
	total := 0
	for _, n := range p.Hits {
		total += n
	}
	return total
}

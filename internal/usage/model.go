package usage

import "time"

// Event is one model request read from a harness log.
type Event struct {
	Time     time.Time
	Harness  string  // adapter ID: claude, codex, pi, opencode, cursor, gemini, antigravity, zed, copilot, hermes
	Surface  Surface // how the harness was used
	Provider string  // lower-case provider ID such as anthropic; "other" when unknown
	Account  string  // Account.Key of the login or key that made the request; "" when the log cannot say
	Billing  Billing // who pays, from the account's kind
	Model    string  // as logged; "unknown" when absent

	Input        int64 // prompt tokens, excluding prompt-cache tokens
	Output       int64 // completion tokens, including reasoning tokens
	CacheRead    int64
	CacheWrite   int64 // prompt-cache writes, excluding 1-hour writes
	CacheWrite1h int64
	Reasoning    int64 // the part of Output spent on reasoning, where the log separates it

	Cost        float64 // the cost in dollars that the harness logged; valid when HasCost
	HasCost     bool
	ServiceTier string // priority, flex or batch where the log records it; "" is standard

	UID      string // identifies one response so copies can be dropped; "" when the log has none
	Session  string // session ID; the log path when the log has no better one
	Project  string // project directory the session ran in; "" when unknown
	Root     string // the harness data directory the log was found under; tells logins apart when a harness has several
	Subagent bool   // the request was made by a subagent or sidechain
}

// Tokens is every token of the request.
func (e Event) Tokens() int64 {
	return e.Input + e.Output + e.CacheRead + e.CacheWrite + e.CacheWrite1h
}

// Context is the size of the prompt the model read for this request.
func (e Event) Context() int64 { return e.Input + e.CacheRead + e.CacheWrite + e.CacheWrite1h }

// Rates are prices in dollars per token.
type Rates struct {
	Input, Output, CacheRead, CacheWrite, CacheWrite1h float64
}

// Pricer prices models from the one price table (internal/ratings). The engine
// prices from several goroutines, so an implementation must be safe for
// concurrent use.
type Pricer interface {
	// Resolve returns the list rates for a model: PricedExact, PricedApprox or
	// PricedNone. provider narrows the lookup and may be "".
	Resolve(provider, model string) (Rates, Priced)
	// Cost prices one event, applying long-context and service-tier
	// surcharges where the table carries them and falling back to the cost
	// the harness recorded.
	Cost(e Event) (float64, Priced)
	// Status says where prices come from and how old they are.
	Status() PriceStatus
}

// PriceStatus describes the price table.
type PriceStatus struct {
	Rows   int
	AsOf   string // newest as_of date in the table, YYYY-MM-DD
	Source string
	Stale  bool
}

// Row is token counts, spend and request count for one model, provider,
// account, harness, project or session, or for the total.
type Row struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"` // includes 1-hour writes
	Reasoning  int64 `json:"reasoning"`

	Cost         float64 `json:"cost"`               // every request at API prices
	Metered      float64 `json:"metered_cost"`       // the part of Cost billed per token: money paid
	Subscription float64 `json:"subscription_value"` // the part of Cost covered by a plan: API-price value

	Requests         int       `json:"requests"`
	UnpricedRequests int       `json:"unpriced_requests,omitempty"` // requests excluded from cost and mean price
	SubagentRequests int       `json:"subagent_requests"`
	SubagentCost     float64   `json:"subagent_cost"`
	MaxContext       int64     `json:"max_context"`
	ContextSum       int64     `json:"-"` // for the mean prompt size
	Last             time.Time `json:"-"`

	Provider string `json:"provider,omitempty"` // for a model, account or session row
	Priced   Priced `json:"priced,omitempty"`   // approximate if any price was approximate
}

// Tokens is every token in the row.
func (r Row) Tokens() int64 { return r.Input + r.Output + r.CacheRead + r.CacheWrite }

// CostPerRequest is the mean across requests with a known price.
func (r Row) CostPerRequest() float64 {
	if n := r.Requests - r.UnpricedRequests; n > 0 {
		return r.Cost / float64(n)
	}
	return 0
}

// MeanContext is the mean prompt size; 0 without requests.
func (r Row) MeanContext() int64 {
	if r.Requests == 0 {
		return 0
	}
	return r.ContextSum / int64(r.Requests)
}

// CacheHit is prompt-cache reads as a share of input, cache reads and cache writes.
func (r Row) CacheHit() float64 {
	whole := r.Input + r.CacheRead + r.CacheWrite
	if whole == 0 {
		return 0
	}
	return float64(r.CacheRead) / float64(whole)
}

// SubagentShare is the share of the row's cost spent by subagents.
func (r Row) SubagentShare() float64 {
	if r.Cost == 0 {
		return 0
	}
	return r.SubagentCost / r.Cost
}

// HarnessKey names one harness and surface, such as claude/cli.
type HarnessKey struct {
	Harness string
	Surface Surface
}

func (k HarnessKey) String() string { return k.Harness + "/" + string(k.Surface) }

// SessionRow is one session's totals.
type SessionRow struct {
	Row
	ID       string
	Harness  string
	Surface  Surface
	Account  string
	Project  string
	Model    string // the model with the highest cost in the session
	First    time.Time
	SharedID bool // another harness logged a session with the same ID
}

// Stats is the statistics for one filter at one moment. Totals and breakdowns
// cover the filter's period; Minutes, Burn, Rate and Active always describe
// recent activity of the events the filter's dimensions select.
type Stats struct {
	Range Range
	Now   time.Time

	Total       Row
	Models      map[string]Row
	modelSplits map[string]map[string]Row // only when different providers use the same name
	Providers   map[string]Row
	Accounts    map[string]Row // by Account.Key; "" collects requests with no known account
	Unassigned  map[string]Row // usage without an account, by provider
	Harnesses   map[HarnessKey]Row
	Projects    map[string]Row
	Sessions    []SessionRow // highest cost first

	SessionCount    int
	UnpricedTokens  int64
	PreviousPartial bool      // some requests in the comparison period were unpriced
	Previous        float64   // spend in the same span one range-length earlier
	Series          []float64 // spend per bucket across the range
	SeriesStart     time.Time // beginning of the first trend bucket
	SeriesWidth     time.Duration
	SeriesLabel     string
	Minutes         [60]int64 // tokens in each of the last 60 minutes, oldest first
	Burn            float64   // dollars per hour, from the last 15 minutes
	Rate            float64   // tokens per minute, over the last 5 minutes
	Active          int       // sessions with a request in the last 5 minutes
	Last            time.Time // newest event of any age
}

// TopProvider is the provider with the highest spend, ties to the most
// tokens; "" without usage.
func (s Stats) TopProvider() string {
	best, found := "", false
	var top Row
	for name, row := range s.Providers {
		if !found || row.Cost > top.Cost || row.Cost == top.Cost && (row.Tokens() > top.Tokens() ||
			row.Tokens() == top.Tokens() && name < best) {
			best, top, found = name, row, true
		}
	}
	return best
}

// Change is spend relative to the previous period (0.25 is a quarter more).
// ok is false when there is nothing to compare.
func (s Stats) Change() (change float64, ok bool) {
	if s.Previous <= 0 || s.PreviousPartial || s.Total.UnpricedRequests > 0 {
		return 0, false
	}
	return s.Total.Cost/s.Previous - 1, true
}

// Spend separates money paid from the API-price value of subscription use.
type Spend struct {
	Metered             float64 // API-priced cost of metered requests in the period
	MeteredUnattributed float64 // estimate that may overlap an organization bill
	MeteredCovered      float64 // the part of Metered that a provider's billing report covers and replaces
	Reported            float64 // what billing endpoints reported for the period; valid when HasReported
	HasReported         bool
	SubscriptionFees    float64 // plan prices prorated over the period
	SubscriptionValue   float64 // API-price value of requests covered by plans
	Free                float64 // API-price value of free-tier requests
	Unknown             float64 // cost of requests whose billing is unknown
}

// Paid adds provider-reported charges, subscription fees and log-priced
// metered requests outside the reports. It excludes metered requests whose
// account is unknown when a report might already cover them.
func (s Spend) Paid() float64 {
	return s.Metered - s.MeteredCovered - s.MeteredUnattributed + s.Reported + s.SubscriptionFees
}

// Snapshot is everything a card, a JSON document or a dashboard frame shows.
type Snapshot struct {
	Now       time.Time
	Filter    Filter
	Stats     Stats
	Spend     Spend
	Plans     []Plan
	Accounts  []Account
	Harnesses []HarnessStatus
	Budgets   []BudgetStatus
	Forecast  Forecast
	Prices    PriceStatus
	Offline   bool
	// FactsStale is true when the provider and plan facts are older than usage.stale_after.
	FactsStale bool
}

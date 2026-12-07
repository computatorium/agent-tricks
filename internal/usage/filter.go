package usage

import "time"

// Filter selects events and rows. The zero Filter selects everything in
// RangeToday. Its text form reads like the question being asked; see
// ParseFilter.
//
// Name lists match case-insensitively; a term matches when it equals the
// value, is a substring of it, or matches it as a glob with * and ?. A term
// starting with ! or - excludes. Within one list terms are alternatives;
// different lists must all match.
type Filter struct {
	Range Range     // the period; "" means RangeToday
	Since time.Time // overrides Range's start when set
	Until time.Time // overrides now as the period's end when set

	Any       []string // bare words: each must match a provider, account, model, harness or project
	Providers []string
	Accounts  []string // match Account.Key or Account.Label
	Models    []string
	Harnesses []string // a harness ID, or harness/surface
	Projects  []string
	Sessions  []string
	Billing   []Billing

	Subagent    bool // valid when HasSubagent: only subagent requests, or only main-thread ones
	HasSubagent bool

	// Thresholds apply to the rows of a breakdown (a model, a session, a
	// project and so on), not to single requests. Zero means no bound.
	MinCost, MaxCost     float64
	MinTokens, MaxTokens int64
}

// Package tips turns data ax has already loaded into a few one-line, actionable
// suggestions, each naming the exact command, key or setting. It does no I/O.
package tips

import (
	"agenttricks/internal/activity"
	"agenttricks/internal/enum"
	"agenttricks/internal/usage"
)

// ID names a tip; usage.tips.hidden lists IDs.
type ID string

const (
	LimitSoon      ID = "limit-soon"
	BudgetPace     ID = "budget-pace"
	SessionWaiting ID = "session-waiting"
	RunUnfinished  ID = "run-unfinished"
	BudgetUnset    ID = "budget-unset"
	TierFit        ID = "tier-fit"
	HooksOff       ID = "hooks-off"
	HarnessUnread  ID = "harness-unread"
	AccountsOff    ID = "accounts-off"
	PricesStale    ID = "prices-stale"
	FactsStale     ID = "facts-stale"
)

// IDs returns every tip ID in catalog order.
func IDs() []ID {
	entries := Catalog()
	ids := make([]ID, len(entries))
	for i := range entries {
		ids[i] = entries[i].ID
	}
	return ids
}

func ParseID(text string) (ID, error) { return enum.Parse("tip", text, IDs()) }

// Level is how urgent a tip is.
type Level string

const (
	LevelWarn Level = "warn"
	LevelAct  Level = "act"
	LevelInfo Level = "info"
)

// Levels returns the levels, most urgent first.
func Levels() []Level { return []Level{LevelWarn, LevelAct, LevelInfo} }

func ParseLevel(text string) (Level, error) { return enum.Parse("tip level", text, Levels()) }

// Sep joins the two clauses of a Text that has two. Renderers that cannot
// show Unicode replace it with their own dot.
const Sep = " · "

// Tip is one suggestion.
type Tip struct {
	ID    ID    `json:"id"`
	Level Level `json:"level"`
	// Text is one clause, or two joined by Sep, with no final period. It is
	// never cut: a renderer short of room cuts it with its own ellipsis.
	Text string `json:"text"`
	Do   string `json:"do"` // the exact command or setting
	// Summary and Detail let interactive views disclose long task descriptions.
	Summary string `json:"-"`
	Detail  string `json:"-"`
	// Screen is the dash.screen ID of the dashboard screen that shows the
	// detail; "" when none does.
	Screen string `json:"screen,omitempty"`
}

// Facts are what the rules read.
type Facts struct {
	Snapshot usage.Snapshot
	Work     activity.Overview
	Option   func(name string) string // settings lookup; nil means every setting at its registry default
}

// Entry is one rule of the catalog; When is its condition in words, for ax help usage.
type Entry struct {
	ID    ID
	Level Level
	When  string
}

// Catalog returns every rule, in the ID order above.
func Catalog() []Entry { return catalog() }

// For returns the tips that apply, most urgent first and then in catalog order, one per ID,
// without those named in usage.tips.hidden; at most limit, or all when limit is 0.
func For(f Facts, limit int) []Tip { return evaluate(f, limit) }

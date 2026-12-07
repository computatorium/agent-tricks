// Package layout defines the dashboard widget catalog and its portable settings value.
package layout

import (
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/enum"
	"agenttricks/internal/failure"
)

const Setting = "dash.layout"

type ID string

const (
	Activity   ID = "activity"
	Spend      ID = "spend"
	Usage      ID = "usage"
	Trend      ID = "trend"
	Pulse      ID = "pulse"
	Models     ID = "models"
	Providers  ID = "providers"
	Limits     ID = "limits"
	Budgets    ID = "budgets"
	Inventory  ID = "inventory"
	Projects   ID = "projects"
	Accounts   ID = "accounts"
	Sessions   ID = "sessions"
	Cache      ID = "cache"
	Context    ID = "context"
	Reasoning  ID = "reasoning"
	Delegation ID = "delegation"
	Surfaces   ID = "surfaces"
	Velocity   ID = "velocity"
	Intensity  ID = "intensity"
	UnitCost   ID = "unitcost"
	Billing    ID = "billing"
	Coverage   ID = "coverage"
	Outlook    ID = "outlook"
	Runway     ID = "runway"
	Resets     ID = "resets"
	History    ID = "history"
	Credits    ID = "credits"
)

type Size string

const (
	Compact  Size = "compact"
	Standard Size = "standard"
	Wide     Size = "wide"
	Tall     Size = "tall"
	Large    Size = "large"
)

func Sizes() []Size { return []Size{Compact, Standard, Wide, Tall, Large} }

func ParseSize(text string) (Size, error) { return enum.Parse("widget size", text, Sizes()) }

type Spec struct {
	ID            ID     `json:"id"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	DefaultSize   Size   `json:"default_size"`
	DefaultHidden bool   `json:"default_hidden"`
}

var catalog = [...]Spec{
	{Activity, "Agent activity", "Working sessions, sessions waiting for input and unfinished ax runs.", Standard, false},
	{Spend, "Spend", "Estimated money paid and the API-price value of subscription use.", Compact, false},
	{Usage, "Token usage", "Requests, sessions, input, output and prompt-cache use.", Compact, false},
	{Trend, "Spend trend", "API-price usage value across the selected period.", Standard, false},
	{Pulse, "Recent usage", "Token activity over the last hour, with the current burn rate.", Standard, false},
	{Models, "Top models", "Models ranked by API-price usage value.", Standard, false},
	{Providers, "Top providers", "Providers ranked by API-price usage value.", Standard, false},
	{Limits, "Subscription limits", "The fullest observed limit windows and their reset times.", Standard, false},
	{Budgets, "Budgets", "Configured spend budgets and the estimated month-end cost.", Standard, true},
	{Inventory, "Harness inventory", "Detected harnesses, readable logs and log coverage.", Standard, true},
	{Projects, "Top projects", "Projects ranked by API-price usage value.", Standard, true},
	{Accounts, "Accounts", "Visible account types and reading status.", Standard, true},
	{Sessions, "Recent sessions", "Usage sessions ranked by their most recent request.", Standard, true},
	{Cache, "Prompt cache", "Prompt tokens served from cache, new writes and hit rates by model.", Standard, true},
	{Context, "Context size", "Typical and peak prompt sizes, with the deepest contexts by model.", Standard, true},
	{Reasoning, "Reasoning tokens", "Reported reasoning within output tokens and the models that produced it.", Compact, true},
	{Delegation, "Subagent usage", "Child requests and their API-price value, broken down by model.", Standard, true},
	{Surfaces, "Harness usage", "Requests and token counts by harness and interface.", Tall, true},
	{Velocity, "Token velocity", "Compare five-, fifteen- and sixty-minute rates against the latest hour.", Wide, true},
	{Intensity, "Session workload", "Request volume per session, ranked by requests with elapsed session spans.", Tall, true},
	{UnitCost, "Cost per request", "Mean API-price value per request, with pricing coverage by model.", Standard, true},
	{Billing, "Billing breakdown", "Provider charges, uncovered metered usage and prorated plan fees.", Standard, true},
	{Coverage, "Pricing coverage", "Priced tokens, gaps and the source of each model’s cost estimate.", Compact, true},
	{Outlook, "Monthly outlook", "Month-to-date usage, daily average and projected month-end spend.", Compact, true},
	{Runway, "Quota runway", "Projected exhaustion, confidence and observations behind each estimate.", Large, true},
	{Resets, "Reset calendar", "Upcoming quota resets and the most recent gifted reset for each window.", Tall, true},
	{History, "Weekly limits", "Busiest recent weeks and how often each account reached a limit.", Standard, true},
	{Credits, "Credit balances", "Observed account balances, grants and expirations in their original units.", Standard, true},
}

func Catalog() []Spec { return slices.Clone(catalog[:]) }

func Find(id ID) (Spec, bool) {
	for _, spec := range catalog {
		if spec.ID == id {
			return spec, true
		}
	}
	return Spec{}, false
}

func ParseID(text string) (ID, error) {
	id := ID(strings.ToLower(strings.TrimSpace(text)))
	if _, found := Find(id); found {
		return id, nil
	}
	ids := make([]ID, 0, len(catalog))
	for _, spec := range catalog {
		ids = append(ids, spec.ID)
	}
	return enum.Parse("widget", text, ids)
}

type Placement struct {
	ID     ID   `json:"id"`
	Size   Size `json:"size"`
	Hidden bool `json:"hidden"`
}

type Layout []Placement

func Default() Layout {
	result := make(Layout, 0, len(catalog))
	for _, spec := range catalog {
		result = append(result, Placement{spec.ID, spec.DefaultSize, spec.DefaultHidden})
	}
	return result
}

// Canonical validates explicit placements and fills omitted ones in catalog order.
// This also gives newly added widgets their defaults for existing preferences.
func Canonical(entries Layout) (Layout, error) {
	result := make(Layout, 0, len(catalog))
	seen := make(map[ID]bool, len(catalog))
	for _, entry := range entries {
		id, err := ParseID(string(entry.ID))
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, failure.New("cannot arrange dashboard widgets", fmt.Sprintf("widget %q appears more than once", id)).Misuse()
		}
		seen[id] = true
		size, err := ParseSize(string(entry.Size))
		if err != nil {
			return nil, err
		}
		result = append(result, Placement{id, size, entry.Hidden})
	}
	for _, entry := range Default() {
		if !seen[entry.ID] {
			result = append(result, entry)
		}
	}
	return result, nil
}

// Parse reads an ordered list of id:size entries, with a leading ! for hidden
// widgets. Blank restores the built-in layout.
func Parse(text string) (Layout, error) {
	if strings.TrimSpace(text) == "" {
		return Default(), nil
	}
	entries := make(Layout, 0, len(catalog))
	for part := range strings.SplitSeq(text, ",") {
		hidden := strings.HasPrefix(strings.TrimSpace(part), "!")
		if hidden {
			part = strings.TrimPrefix(strings.TrimSpace(part), "!")
		}
		id, size, ok := strings.Cut(part, ":")
		if !ok {
			return nil, failure.New("cannot read dashboard layout", "each entry needs a widget and size").WithHint("ax config set dash.layout 'activity:standard,spend:compact' --user").Misuse()
		}
		entries = append(entries, Placement{ID(id), Size(size), hidden})
	}
	return Canonical(entries)
}

func (l Layout) String() string {
	var result strings.Builder
	for i, entry := range l {
		if i > 0 {
			result.WriteByte(',')
		}
		if entry.Hidden {
			result.WriteByte('!')
		}
		result.WriteString(string(entry.ID))
		result.WriteByte(':')
		result.WriteString(string(entry.Size))
	}
	return result.String()
}

func (l Layout) position(id ID) (Layout, int, error) {
	normalized, err := Canonical(l)
	if err != nil {
		return nil, 0, err
	}
	id, err = ParseID(string(id))
	if err != nil {
		return nil, 0, err
	}
	return normalized, slices.IndexFunc(normalized, func(p Placement) bool { return p.ID == id }), nil
}

// Move returns a new layout with the widget moved by delta places, clamped to
// either end. Hidden placements keep their positions while they are hidden.
func (l Layout) Move(id ID, delta int) (Layout, error) {
	l, from, err := l.position(id)
	if err != nil {
		return nil, err
	}
	to := from + max(-from, min(delta, len(l)-1-from))
	entry := l[from]
	if to < from {
		copy(l[to+1:from+1], l[to:from])
	} else {
		copy(l[from:to], l[from+1:to+1])
	}
	l[to] = entry
	return l, nil
}

// Set updates a widget without mutating the layout callers already hold.
func (l Layout) Set(id ID, size Size, hidden bool) (Layout, error) {
	l, index, err := l.position(id)
	if err != nil {
		return nil, err
	}
	size, err = ParseSize(string(size))
	if err != nil {
		return nil, err
	}
	l[index].Size = size
	l[index].Hidden = hidden
	return l, nil
}

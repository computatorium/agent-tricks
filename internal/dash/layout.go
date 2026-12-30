package dash

import (
	"slices"
	"strings"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/dash/view"
	"agenttricks/internal/login"
	"agenttricks/internal/usage"
)

const LayoutSetting = layout.Setting

type WidgetID = layout.ID
type WidgetSize = layout.Size
type WidgetPlacement = layout.Placement
type WidgetSpec = layout.Spec
type Layout = layout.Layout

const (
	WidgetCompact  = layout.Compact
	WidgetStandard = layout.Standard
	WidgetWide     = layout.Wide
	WidgetLarge    = layout.Large
	WidgetTall     = layout.Tall
)

func WidgetCatalog() []WidgetSpec                     { return layout.Catalog() }
func WidgetSizes() []WidgetSize                       { return layout.Sizes() }
func ParseWidgetID(text string) (WidgetID, error)     { return layout.ParseID(text) }
func ParseWidgetSize(text string) (WidgetSize, error) { return layout.ParseSize(text) }
func DefaultLayout() Layout                           { return layout.Default() }
func ParseLayout(text string) (Layout, error)         { return layout.Parse(text) }
func CanonicalLayout(entries Layout) (Layout, error)  { return layout.Canonical(entries) }

// ResolveLayout honors saved choices and uses the available dashboard data
// to choose initial visibility when no explicit preference exists.
func ResolveLayout(raw string, s usage.Snapshot, work activity.Overview, logins []login.HarnessStatus) Layout {
	if strings.TrimSpace(raw) != "" {
		if configured, err := ParseLayout(raw); err == nil {
			return configured
		}
	}
	shown := adaptiveWidgetIDs(s, work, logins)
	result := DefaultLayout()
	if s.Stats.Total.Requests == 0 {
		slices.SortStableFunc(result, func(a, b WidgetPlacement) int {
			return idleWidgetPriority(a) - idleWidgetPriority(b)
		})
	}
	for i := range result {
		result[i].Hidden = !shown[result[i].ID]
	}
	return result
}

// webLayout keeps the default Usage summary focused on usage. Live work
// and quota windows have their own tabs. Explicit layouts stay shared.
func webLayout(raw string, s usage.Snapshot, work activity.Overview, logins []login.HarnessStatus) Layout {
	if raw != "" {
		return ResolveLayout(raw, s, work, logins)
	}
	entries := DefaultLayout()
	focus := []WidgetID{layout.Spend, layout.Usage, layout.Trend, layout.Providers, layout.Models, layout.Budgets}
	for i, item := range entries {
		switch item.ID {
		case layout.Spend, layout.Usage:
			entries[i].Hidden = s.Stats.Total.Requests == 0 && s.Spend == (usage.Spend{})
		case layout.Trend:
			entries[i].Size = WidgetWide
			entries[i].Hidden = s.Stats.Total.Cost == 0 || len(s.Stats.Series) == 0
		case layout.Providers:
			entries[i].Hidden = len(s.Stats.Providers) == 0
		case layout.Models:
			entries[i].Hidden = len(s.Stats.Models) == 0
		case layout.Budgets:
			entries[i].Size = WidgetWide
			entries[i].Hidden = len(s.Budgets) == 0
		default:
			entries[i].Hidden = true
		}
	}
	slices.SortStableFunc(entries, func(a, b WidgetPlacement) int {
		rank := func(id WidgetID) int {
			if i := slices.Index(focus, id); i >= 0 {
				return i
			}
			return len(focus)
		}
		return rank(a.ID) - rank(b.ID)
	})
	return entries
}

func adaptiveWidgetIDs(s usage.Snapshot, work activity.Overview, logins []login.HarnessStatus) map[WidgetID]bool {
	stats := s.Stats
	shown := map[WidgetID]bool{
		layout.Activity:   work.Loaded && (len(work.Hooks) != 0 || len(work.Waiting())+len(work.Working())+len(work.Unfinished()) != 0),
		layout.Spend:      stats.Total.Requests > 0 || s.Spend != (usage.Spend{}),
		layout.Usage:      stats.Total.Requests > 0,
		layout.Cache:      stats.Total.CacheRead > 0,
		layout.Delegation: stats.Total.SubagentRequests > 0,
		layout.Trend:      stats.Total.Cost > 0 && len(stats.Series) > 0,
		layout.Models:     len(stats.Models) > 0,
		layout.Providers:  len(stats.Providers) > 0,
		layout.Budgets:    len(s.Budgets) > 0 || s.Forecast.MonthEnd > 0,
		layout.Inventory:  len(view.Harnesses(s)) > 0,
		layout.Accounts:   len(view.Accounts(s, logins)) > 0,
	}
	for _, tokens := range stats.Minutes {
		if tokens > 0 {
			shown[layout.Pulse] = true
			break
		}
	}
	for _, plan := range view.Plans(s) {
		if len(plan.Windows) > 0 {
			shown[layout.Limits] = true
			for _, window := range plan.Windows {
				if window.GiftedReset != nil {
					shown[layout.Resets] = true
				}
				if window.Exhaustion != nil || window.GiftedReset != nil || (window.Used >= 1 && window.Resets.After(s.Now)) {
					shown[layout.Runway] = true
				}
			}
		}
	}
	for _, visible := range shown {
		if visible {
			return shown
		}
	}
	shown[layout.Usage] = true
	return shown
}

func idleWidgetPriority(placement WidgetPlacement) int {
	switch placement.ID {
	case layout.Inventory:
		return 0
	case layout.Accounts:
		return 1
	default:
		return 2
	}
}

package dash

import (
	"slices"
	"strings"
	"sync"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage/report"
)

// action is what a key does.
type action int

const (
	actQuit action = iota + 1
	actHelp
	actNextScreen
	actPrevScreen
	actScreenLetter
	actRangeNumber
	actRangeStep
	actFilter
	actPick
	actOpen
	actDetailFilter
	actBack
	actPalette
	actLayout
	actDismissTip
	actSources
	actEdit
	actPopTerm
	actClearFilter
	actSort
	actReverse
	actRefresh
	actLogo
	actToggleView
	actMove
	actUse
)

// scope says where a binding applies.
type scope int

const (
	scopeAll    scope = iota
	scopeTable        // the screens that are tables
	scopeRows         // the screens whose rows Enter opens: the tables and the agents screen
	scopeDetail       // the detail pane, which opens from a row
	scopeOverview
	scopePlans
	scopeSessions
	scopeSettings
	scopeAccounts
)

// title names the scope in the generated reference.
func (s scope) title() string {
	switch s {
	case scopeTable:
		return "Keys on the table screens"
	case scopeRows:
		return "Keys on the screens with rows"
	case scopeDetail:
		return "Keys in the detail pane"
	case scopeOverview:
		return "Keys on the overview"
	case scopePlans:
		return "Keys on the plans screen"
	case scopeSessions:
		return "Keys on the sessions screen"
	case scopeSettings:
		return "Keys on the settings screen"
	case scopeAccounts:
		return "Keys on the accounts screen"
	}
	return "Keys everywhere"
}

// binding is one row of the key table. The handler, the footer hints, the
// help overlay and the docs page all read it.
type binding struct {
	act   action
	keys  []tui.Key
	name  string // the keys as shown
	text  string // what they do
	hint  string // the footer's short form; "" keeps it out of the footer
	scope scope
}

func chars(letters string) []tui.Key {
	keys := make([]tui.Key, 0, len(letters))
	for _, r := range letters {
		keys = append(keys, tui.Char(r))
	}
	return keys
}

// bindings is the key table, built once; callers must not change it. Keys
// that mean something different in an overlay (typing, Enter, Esc) are handled
// by the overlay and listed here for the help and docs only through the rows
// that name them.
var bindings = sync.OnceValue(func() []binding {
	var letters []tui.Key
	var names, titles []string
	for _, spec := range screenList() {
		letters = append(letters, tui.Char(spec.letter))
		names = append(names, string(spec.letter))
		titles = append(titles, spec.title)
	}
	return []binding{
		{actQuit, []tui.Key{tui.Char('q'), {Code: tui.KeyEscape}, tui.Ctrl('c')}, "q Esc Ctrl-C", "quit; Esc first goes back one level or removes the last filter term", "q quit", scopeAll},
		{actPalette, chars(":"), ":", "open the command palette: screens, questions, ranges", ": commands", scopeAll},
		{actHelp, chars("?"), "?", "show or hide this help", "? help", scopeAll},
		{actNextScreen, []tui.Key{{Code: tui.KeyTab}}, "Tab", "next screen", "Tab screen", scopeAll},
		{actPrevScreen, []tui.Key{{Code: tui.KeyShiftTab}}, "Shift-Tab", "previous screen", "", scopeAll},
		{actScreenLetter, letters, strings.Join(names, " "), "go to " + strings.Join(titles, ", "), "", scopeAll},
		{actRangeNumber, chars("1234"), "1 2 3 4", "range: today, 7d, 30d, all", "1-4 range", scopeAll},
		{actRangeStep, chars("[]"), "[ ]", "previous or next range", "", scopeAll},
		{actFilter, chars("/"), "/", "type a filter; shows what it means and what is wrong with it", "/ filter", scopeAll},
		{actPick, chars("f"), "f", "pick a filter term: a dimension, then a value from the current data", "f pick", scopeAll},
		{actOpen, []tui.Key{{Code: tui.KeyEnter}}, "Enter", "open the selected row: everything about it", "Enter open", scopeRows},
		{actDetailFilter, []tui.Key{{Code: tui.KeyEnter}}, "Enter", "filter every screen to this row", "Enter filter", scopeDetail},
		{actBack, []tui.Key{{Code: tui.KeyEscape}, {Code: tui.KeyBackspace}, tui.Char('q')}, "Esc Backspace q", "back to the screen", "Esc back", scopeDetail},
		{actEdit, []tui.Key{{Code: tui.KeyEnter}}, "Enter", "edit the selected setting", "Enter edit", scopeSettings},
		{actPopTerm, []tui.Key{{Code: tui.KeyBackspace}, tui.Char('x')}, "Backspace x", "remove the last filter term", "x undo", scopeAll},
		{actClearFilter, chars("X"), "X", "clear the filter", "", scopeAll},
		{actSort, chars("s"), "s", "sort by the next column; after the last, back to spend", "s sort", scopeTable},
		{actReverse, chars("S"), "S", "reverse the sort", "", scopeTable},
		{actRefresh, chars("r"), "r", "read the logs and query accounts now", "r refresh", scopeAll},
		{actLayout, chars("w"), "w", "edit dashboard widget order, visibility and size", "w layout", scopeOverview},
		{actLogo, chars("lL"), "l L", "next or previous logo", "l logo", scopeOverview},
		{actDismissTip, chars("d"), "d", "hide the first tip; usage.tips.hidden brings it back", "d hide tip", scopeOverview},
		{actSources, chars("i"), "i", "show or hide the plan notes and where the provider rules come from", "i sources", scopePlans},
		{actUse, chars("u"), "u", "choose the selected account for new launches when the harness supports separate account directories", "u use", scopeAccounts},
		{actToggleView, chars("v"), "v", "sessions or projects", "v sessions/projects", scopeSessions},
		{actMove, []tui.Key{{Code: tui.KeyUp}, {Code: tui.KeyDown}, {Code: tui.KeyPageUp}, {Code: tui.KeyPageDown}, {Code: tui.KeyHome}, {Code: tui.KeyEnd}},
			"Up Down PgUp PgDn Home End", "move the selection or scroll", "", scopeAll},
		{actMove, []tui.Key{{Code: tui.KeyUp}, {Code: tui.KeyDown}, {Code: tui.KeyPageUp}, {Code: tui.KeyPageDown}, {Code: tui.KeyHome}, {Code: tui.KeyEnd}},
			"Up Down PgUp PgDn Home End", "scroll", "", scopeDetail},
	}
})

// appliesTo reports whether a binding works on a screen.
func (b binding) appliesTo(spec screenSpec) bool {
	switch b.scope {
	case scopeTable:
		return spec.kind == kindTable
	case scopeRows:
		return spec.kind == kindTable || spec.id == screenAgents
	case scopeDetail:
		return false // only the detail pane reads these
	case scopeOverview:
		return spec.id == screenOverview
	case scopePlans:
		return spec.id == screenPlans
	case scopeSessions:
		return spec.id == screenSessions
	case scopeSettings:
		return spec.kind == kindList
	case scopeAccounts:
		return spec.id == screenAccounts
	}
	return true
}

// find returns the binding for a key on a screen.
func find(spec screenSpec, key tui.Key) (binding, bool) {
	return lookup(key, func(b binding) bool { return b.appliesTo(spec) })
}

// findDetail returns the binding for a key in the detail pane: the pane's own
// keys first, then the keys that work everywhere.
func findDetail(key tui.Key) (binding, bool) {
	if b, ok := lookup(key, func(b binding) bool { return b.scope == scopeDetail }); ok {
		return b, true
	}
	return lookup(key, func(b binding) bool { return b.scope == scopeAll })
}

func lookup(key tui.Key, applies func(binding) bool) (binding, bool) {
	for _, b := range bindings() {
		if applies(b) {
			for _, k := range b.keys {
				if k == key {
					return b, true
				}
			}
		}
	}
	return binding{}, false
}

// footerHints is the footer text for a screen, or for the detail pane, fitted
// to width: the hints of the screen come first and the ones that work
// everywhere follow, dropped from the end as the room shrinks.
func footerHints(spec screenSpec, detail bool, width int, unicode bool) string {
	own := collectHints(func(b binding) bool {
		if detail {
			return b.scope == scopeDetail
		}
		return b.scope != scopeAll && b.appliesTo(spec)
	})
	everywhere := collectHints(func(b binding) bool { return b.scope == scopeAll && !(detail && b.act == actQuit) })
	dot := report.Dot(unicode)
	for len(everywhere) > 0 && tui.TextWidth(strings.Join(append(slices.Clone(own), everywhere...), dot)) > width {
		everywhere = everywhere[:len(everywhere)-1]
	}
	return strings.Join(append(own, everywhere...), dot)
}

func collectHints(applies func(binding) bool) []string {
	var parts []string
	for _, b := range bindings() {
		if b.hint != "" && applies(b) {
			parts = append(parts, b.hint)
		}
	}
	return parts
}

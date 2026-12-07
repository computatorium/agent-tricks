package dash

import (
	"slices"
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/tui/logo"
	"agenttricks/internal/usage"
)

// handle applies one event and reports whether the dashboard should quit.
func (m *model) handle(event tui.Event) (quit bool) {
	if event.Kind != tui.EventKey {
		m.version++ // a resize: the size is in the frame key, this keeps the order of events visible
		return false
	}
	if event.Key == tui.Ctrl('c') {
		return true
	}
	m.version++
	switch m.mode {
	case modeHelp:
		m.helpKey(event.Key)
	case modeFilter:
		m.filterKey(event.Key)
	case modePickDimension, modePickValue:
		m.pickKey(event.Key)
	case modeEdit:
		m.editKey(event.Key)
	case modeDetail:
		m.detailKey(event.Key)
	case modePalette:
		m.paletteKey(event.Key)
	case modeLayout:
		m.layoutKey(event.Key)
	default:
		return m.normalKey(event.Key)
	}
	return false
}

// normalKey handles a key when no overlay is open.
func (m *model) normalKey(key tui.Key) (quit bool) {
	m.status = ""
	b, ok := find(screenSpecOf(m.screen), key)
	if !ok {
		return false
	}
	// Esc goes back one level: a filter the user set is undone before the
	// dashboard quits.
	if b.act == actQuit && key.Code == tui.KeyEscape && m.popUndo() {
		return false
	}
	return m.perform(b, key)
}

// perform does what a binding says and reports whether the dashboard should
// quit. The detail pane uses it for the keys that work everywhere.
func (m *model) perform(b binding, key tui.Key) (quit bool) {
	switch b.act {
	case actQuit:
		return true
	case actHelp:
		m.mode, m.help = modeHelp, 0
	case actNextScreen:
		m.stepScreen(1)
	case actPrevScreen:
		m.stepScreen(-1)
	case actScreenLetter:
		m.gotoLetter(key.Rune)
	case actRangeNumber:
		m.rng = usage.Ranges()[int(key.Rune-'1')]
	case actRangeStep:
		m.stepRange(map[rune]int{'[': -1, ']': 1}[key.Rune])
	case actFilter:
		m.mode, m.input = modeFilter, tui.NewInput(m.filter.String())
	case actPick:
		m.openPicker()
	case actOpen:
		m.openDetail()
	case actPalette:
		m.openPalette()
	case actLayout:
		m.openLayoutEditor()
	case actDismissTip:
		m.dismissTip()
	case actSources:
		m.sources = !m.sources
	case actEdit:
		m.openEditor()
	case actPopTerm:
		m.popTerm()
	case actClearFilter:
		m.remember()
		m.filter = usage.Filter{}
	case actSort, actReverse:
		m.changeSort(b.act)
	case actRefresh:
		m.requestRefresh()
	case actLogo:
		m.stepLogo(map[rune]int{'l': 1, 'L': -1}[key.Rune])
	case actToggleView:
		m.projects = !m.projects
	case actMove:
		m.move(key)
	case actUse:
		m.useAccount()
	}
	return false
}

func (m *model) stepScreen(by int) {
	specs := screenList()
	m.screen = specs[(screenIndex(m.screen)+by+len(specs))%len(specs)].id
}

func (m *model) gotoLetter(letter rune) {
	for _, spec := range screenList() {
		if spec.letter == letter {
			m.screen = spec.id
		}
	}
}

func (m *model) stepRange(by int) {
	ranges := usage.Ranges()
	i := slices.Index(ranges, m.rng)
	m.rng = ranges[(i+by+len(ranges))%len(ranges)]
}

func (m *model) stepLogo(by int) {
	choices := logo.Choices()
	i := slices.Index(choices, m.choice)
	m.choice = choices[(i+by+len(choices))%len(choices)]
}

// popUndo goes back to the filter as it was before the latest change and
// reports whether there was one to go back to.
func (m *model) popUndo() bool {
	for len(m.undo) > 0 {
		last := m.undo[len(m.undo)-1]
		m.undo = m.undo[:len(m.undo)-1]
		if last == m.filter.String() {
			continue
		}
		if restored, err := usage.ParseFilter(last); err == nil {
			restored.Range = ""
			m.filter = restored
			return true
		}
	}
	return false
}

// popTerm removes the last term typed or picked. A filter the dashboard
// opened with has no history, and then the last term in the filter's own
// order goes.
func (m *model) popTerm() {
	if m.popUndo() {
		return
	}
	terms := splitTerms(m.filter.String())
	if len(terms) == 0 {
		m.status = "no filter terms to remove"
		return
	}
	rest, err := usage.ParseFilter(strings.Join(terms[:len(terms)-1], " "))
	if err != nil {
		m.status = err.Error()
		return
	}
	m.filter = rest
}

// changeSort cycles or reverses the sort of the table on screen.
func (m *model) changeSort(act action) {
	g, ok := m.gridOf(m.tableKey())
	if !ok {
		return
	}
	state := m.sortFor(m.tableKey())
	if act == actSort {
		state = state.next(len(g.columns))
	} else {
		state.reverse = !state.reverse
	}
	m.sorts[m.tableKey()] = state
}

func (m *model) sortFor(id screenID) sortState {
	if state, ok := m.sorts[id]; ok {
		return state
	}
	return naturalOrder
}

// tableKey names the table on screen; the sessions screen has two.
func (m *model) tableKey() screenID {
	if m.screen == screenSessions && m.projects {
		return screenProjects
	}
	return m.screen
}

func (m *model) tableFor(id screenID) *tui.Table {
	t, ok := m.tables[id]
	if !ok {
		t = &tui.Table{}
		m.tables[id] = t
	}
	return t
}

// move reacts to the movement keys according to the screen.
func (m *model) move(key tui.Key) {
	switch screenSpecOf(m.screen).kind {
	case kindTable:
		m.tableFor(m.tableKey()).Handle(key)
	case kindScroll:
		if m.screen == screenAgents {
			m.moveAgents(key)
			return
		}
		m.scroll[m.screen] = max(m.scroll[m.screen]+scrollBy(key), 0)
	case kindList:
		m.moveSetting(key)
	}
}

// scrollBy is how far a movement key scrolls; Home and End go to the ends.
func scrollBy(key tui.Key) int {
	const page, ends = 10, 1 << 20
	switch key.Code {
	case tui.KeyUp:
		return -1
	case tui.KeyDown:
		return 1
	case tui.KeyPageUp:
		return -page
	case tui.KeyPageDown:
		return page
	case tui.KeyHome:
		return -ends
	case tui.KeyEnd:
		return ends
	}
	return 0
}

// pickable lists the dimensions the picker offers: those with values in the data.
func pickable() []usage.Dimension {
	var out []usage.Dimension
	for _, d := range usage.Dimensions() {
		switch d {
		case usage.DimRange, usage.DimSince, usage.DimUntil, usage.DimCost, usage.DimTokens:
		default:
			out = append(out, d)
		}
	}
	return out
}

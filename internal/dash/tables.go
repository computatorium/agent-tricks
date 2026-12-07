package dash

import "agenttricks/internal/usage"

// gridKey is everything a table's rows depend on. The clock is not in it: a
// second that changes nothing but the clock must not rebuild a table.
type gridKey struct {
	table   screenID
	snap    uint64
	logins  uint64
	sort    sortState
	unicode bool
}

// gridEntry is a table's built and sorted rows, kept while its key holds.
type gridEntry struct {
	key  gridKey
	g    grid
	rows []dataRow
}

// buildGrid builds the table of a screen from a snapshot; ok is false for
// screens that are not tables.
func buildGrid(id screenID, s usage.Snapshot, logins loginView, unicode bool) (g grid, ok bool) {
	switch id {
	case screenProviders:
		return providersGrid(s, unicode), true
	case screenAccounts:
		return accountsGrid(s, logins, unicode), true
	case screenModels:
		return modelsGrid(s, unicode), true
	case screenSessions:
		return sessionsGrid(s, unicode), true
	case screenProjects:
		return projectsGrid(s, unicode), true
	}
	return grid{}, false
}

// tableData is a table screen's grid and its rows in the order of its sort.
// It rebuilds when the snapshot, managed logins, sort or glyph set changes.
func (m *model) tableData(id screenID) (grid, []dataRow, bool) {
	key := gridKey{table: id, snap: m.snapSeq, logins: m.loginSeq, sort: m.sortFor(id), unicode: m.o.Device.Theme().Unicode}
	if e, ok := m.grids[id]; ok && e.key == key {
		return e.g, e.rows, true
	}
	g, ok := buildGrid(id, m.snap, m.logins, key.unicode)
	if !ok {
		return grid{}, nil, false
	}
	m.gridBuilds++
	e := gridEntry{key: key, g: g, rows: g.sorted(key.sort)}
	m.grids[id] = e
	return e.g, e.rows, true
}

// gridOf is the grid of a table screen; ok is false for other screens.
func (m *model) gridOf(id screenID) (grid, bool) {
	g, _, ok := m.tableData(id)
	return g, ok
}

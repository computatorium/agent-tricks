package dash

import (
	"cmp"
	"slices"
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
	"agenttricks/internal/usage/report"
)

// filterKey edits the filter text. Enter keeps it when it parses.
func (m *model) filterKey(key tui.Key) {
	switch key.Code {
	case tui.KeyEscape:
		m.mode = modeNone
	case tui.KeyEnter:
		parsed, err := usage.ParseFilter(m.input.Value())
		if err != nil {
			return // the overlay already shows the error
		}
		if parsed.Range != "" {
			m.rng, parsed.Range = parsed.Range, ""
		}
		m.rememberTyped(m.input.Value())
		m.filter, m.mode = parsed, modeNone
		m.tableFor(m.tableKey()).Selected = 0
	default:
		m.input.Handle(key)
	}
}

// openPicker starts the two-step picker with the dimensions.
func (m *model) openPicker() {
	dimensions := pickable()
	items := make([]string, len(dimensions))
	for i, d := range dimensions {
		items[i] = string(d)
	}
	m.mode, m.pick, m.pickLoading = modePickDimension, &tui.PickList{Items: items}, false
}

// pickKey moves through the picker: Enter on a dimension lists its values
// from the data, Enter on a value sets that dimension's filter.
func (m *model) pickKey(key tui.Key) {
	switch key.Code {
	case tui.KeyEscape:
		m.mode = modeNone
	case tui.KeyEnter:
		m.pickEnter()
	default:
		m.pick.Handle(key)
	}
}

func (m *model) pickEnter() {
	if m.pickLoading {
		return // the values are still being worked out
	}
	if m.pick.Value() == "" {
		m.mode = modeNone
		return
	}
	if m.mode == modePickDimension {
		dim, session, f := usage.Dimension(m.pick.Value()), m.o.Session, m.activeFilter()
		m.pickDim = dim
		m.mode, m.pick, m.pickLoading = modePickValue, &tui.PickList{}, true
		m.run(func() func(*model) { // the aggregation runs off the loop
			items, labels := valuesOf(session, f, dim)
			return func(m *model) {
				if m.mode == modePickValue && m.pickDim == dim {
					m.pick.Items, m.pick.Labels, m.pickLoading = items, labels, false
				}
			}
		})
		return
	}
	m.remember()
	if err := m.filter.SetExact(string(m.pickDim), m.pick.Value()); err != nil {
		m.status = err.Error()
	}
	m.mode = modeNone
}

// valuesOf lists the values a dimension has in the data, ignoring what the
// filter already says about that dimension, highest spend first.
//
// The values are what the filter is set to, the same as a drill on a row
// sets; labels, when not nil, are what the picker shows for each. Accounts
// are set by key and shown by label.
func valuesOf(session *app.Session, f usage.Filter, d usage.Dimension) (values, labels []string) {
	f.Clear(d)
	return pickValuesOf(session.Snapshot(f), d)
}

// pickValuesOf is valuesOf for a snapshot already taken.
func pickValuesOf(snap usage.Snapshot, d usage.Dimension) (values, labels []string) {
	stats := snap.Stats
	switch d {
	case usage.DimProvider:
		return namesByCost(stats.Providers, func(id string) string { return id }), nil
	case usage.DimAccount:
		values = namesByCost(stats.Accounts, func(key string) string { return key })
		for _, key := range values {
			labels = append(labels, report.AccountLabel(snap, key))
		}
		return values, labels
	case usage.DimModel:
		return namesByCost(stats.Models, func(name string) string { return name }), nil
	case usage.DimProject:
		return namesByCost(stats.Projects, func(path string) string { return path }), nil
	case usage.DimHarness:
		return harnessValues(stats), nil
	case usage.DimSession:
		return sessionValues(stats), nil
	case usage.DimBilling:
		return namesOf(usage.Billings()), nil
	case usage.DimSubagent:
		return []string{"yes", "no"}, nil
	}
	return nil, nil
}

func namesOf[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// namesByCost lists the shown names of a keyed set of rows, highest spend
// first; rows with no name are left out.
func namesByCost(rows map[string]usage.Row, show func(key string) string) []string {
	keys := make([]string, 0, len(rows))
	for key := range rows {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(rows[b].Cost, rows[a].Cost), cmp.Compare(rows[b].Tokens(), rows[a].Tokens()), cmp.Compare(a, b))
	})
	var out []string
	for _, key := range keys {
		if name := show(key); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func harnessValues(stats usage.Stats) []string {
	rows := map[string]usage.Row{}
	for key, row := range stats.Harnesses {
		whole := rows[key.Harness]
		whole.Cost += row.Cost
		whole.Input += row.Input + row.Output
		rows[key.Harness] = whole
	}
	return namesByCost(rows, func(id string) string { return id })
}

// maxSessionValues bounds the session list: a long history has thousands.
const maxSessionValues = 100

func sessionValues(stats usage.Stats) []string {
	var out []string
	for _, s := range stats.Sessions {
		if len(out) == maxSessionValues {
			break
		}
		out = append(out, s.ID)
	}
	return out
}

// maxUndo bounds the undo stack.
const maxUndo = 50

// remember records the filter as it is now, before a change, for popTerm.
func (m *model) remember() {
	m.undo = append(m.undo, m.filter.String())
	if len(m.undo) > maxUndo {
		m.undo = m.undo[len(m.undo)-maxUndo:]
	}
}

// rememberTyped records the states a typed filter passes through: the filter
// before it, then each prefix of its terms, so x removes the term typed last.
func (m *model) rememberTyped(text string) {
	m.remember()
	terms := splitTerms(text)
	for i := 1; i < len(terms); i++ {
		prefix, err := usage.ParseFilter(strings.Join(terms[:i], " "))
		if err != nil {
			continue
		}
		prefix.Range = ""
		if last := m.undo[len(m.undo)-1]; last != prefix.String() {
			m.undo = append(m.undo, prefix.String())
		}
	}
}

package dash

// ReferenceRow is one key or term with what it does.
type ReferenceRow struct{ Keys, Text string }

// ReferenceSection is a titled group of rows.
type ReferenceSection struct {
	Title string
	Rows  []ReferenceRow
}

// Reference is the dashboard's screens (title, letter, question), keys grouped by where they apply,
// and filter terms, generated from the screen and key tables for ax help usage.
func Reference() []ReferenceSection {
	screens := ReferenceSection{Title: "Screens"}
	for _, spec := range screenList() {
		screens.Rows = append(screens.Rows, ReferenceRow{Keys: string(spec.letter), Text: spec.title + ": " + spec.question})
	}
	sections := []ReferenceSection{screens}
	index := map[scope]int{}
	for _, b := range bindings() {
		i, seen := index[b.scope]
		if !seen {
			i = len(sections)
			index[b.scope] = i
			sections = append(sections, ReferenceSection{Title: b.scope.title()})
		}
		sections[i].Rows = append(sections[i].Rows, ReferenceRow{Keys: b.name, Text: b.text})
	}
	return append(sections, ReferenceSection{Title: "Filter terms, typed after /", Rows: filterRows()})
}

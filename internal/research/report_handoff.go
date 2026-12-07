package research

import (
	"fmt"
	"slices"
	"strings"
)

// Handoff bounds what enters a worker's context. The full brief remains available by ID.
func (b Brief) Handoff() string {
	display, _ := b.HandoffSources()
	return display
}

// HandoffSources returns the exact source numbers listed alongside the bounded brief.
func (b Brief) HandoffSources() (string, []int) {
	text, sources, _ := b.HandoffEvidence()
	return text, sources
}

// HandoffEvidence also identifies which source rows include retrieved passages.
func (b Brief) HandoffEvidence() (string, []int, []int) {
	var out strings.Builder
	fmt.Fprintf(&out, "Research brief %s\nQuestion: %s\n", b.ID, excerpt(b.Question, 600))
	if b.SearchTemplate != nil && b.SearchTemplate.Query != "" {
		fmt.Fprintf(&out, "Suggested public search terms: %s\n", excerpt(b.SearchTemplate.Query, 240))
	}
	if b.Clarification != "" {
		fmt.Fprintf(&out, "Earlier clarification: %s\n", excerpt(b.Clarification, 400))
	}
	lead := b.handoffSynthesis()
	firstNote := max(0, len(b.Notes)-8)
	ids := b.handoffIDs(lead, firstNote)
	opened := b.handoffPassages(ids)
	writeNote := func(n Note, synthesis bool) { b.writeHandoffNote(&out, n, synthesis, ids, opened) }
	if len(lead) > 0 {
		out.WriteString("Lead synthesis\n")
		for _, n := range lead {
			writeNote(n, true)
		}
		if omitted := len(b.Synthesis) - len(lead); omitted > 0 {
			fmt.Fprintf(&out, "%d more lead notes in the saved brief.\n", omitted)
		}
	}
	if firstNote > 0 {
		fmt.Fprintf(&out, "%d earlier notes in the saved brief.\n", firstNote)
	}
	for _, n := range b.Notes[firstNote:] {
		if n.Passage == nil {
			writeNote(n, false)
		}
	}
	passageIDs := b.writeHandoffSources(&out, ids, opened)
	b.writeHandoffSearches(&out)
	fmt.Fprintf(&out, "Full record: ax research show %s\n", b.ID)
	return out.String(), ids, passageIDs
}

func (b Brief) writeHandoffNote(out *strings.Builder, n Note, synthesis bool, ids []int, opened map[int][]Passage) {
	fmt.Fprintf(out, "%s · %s", n.displayKind(), excerpt(n.Text, 600))
	for _, id := range ids {
		if !slices.Contains(n.Cites, id) {
			continue
		}
		fmt.Fprintf(out, " [S%d]", id)
		link := b.Sources[id-1].URL
		if !synthesis && len(opened[id]) == 0 && len(link) <= 360 {
			fmt.Fprintf(out, " %s", link)
		}
	}
	out.WriteByte('\n')
}

// writeHandoffSources lists the numbered sources and returns the ids that have opened passages.
func (b Brief) writeHandoffSources(out *strings.Builder, ids []int, opened map[int][]Passage) []int {
	var passageIDs []int
	if len(ids) > 0 {
		out.WriteString("Numbered sources and opened evidence\n")
	}
	for _, id := range ids {
		s := b.Sources[id-1]
		fmt.Fprintf(out, "[S%d] %s · %s · %s\n", id, excerpt(s.Title, 240), excerpt(s.label(), 100), handoffURL(s.URL))
		if len(opened[id]) == 0 {
			fmt.Fprintf(out, "Index summary: %s\n", excerpt(s.Summary, 240))
			continue
		}
		passageIDs = append(passageIDs, id)
		for _, p := range opened[id] {
			kind := p.Kind
			if kind == "" {
				kind = "copy"
			}
			fmt.Fprintf(out, "Opened %s · %s · %s\n%s\n", excerpt(kind, 40), excerpt(p.Location, 200), handoffURL(p.URL), excerpt(p.Text, 500))
		}
	}
	return passageIDs
}

func (b Brief) writeHandoffSearches(out *strings.Builder) {
	for _, s := range b.Searches[max(0, len(b.Searches)-3):] {
		fmt.Fprintf(out, "Search query: %s", excerpt(s.Query, 240))
		if s.Since != "" {
			fmt.Fprintf(out, " · from %s", s.Since)
		}
		if s.Until != "" {
			fmt.Fprintf(out, " · through %s", s.Until)
		}
		out.WriteByte('\n')
		for _, hit := range s.Cache[:min(4, len(s.Cache))] {
			fmt.Fprintf(out, "Cache · %s\n", excerpt(hit, 200))
		}
		for _, issue := range s.Issues[:min(4, len(s.Issues))] {
			fmt.Fprintf(out, "Search gap · %s\n", excerpt(issue, 200))
		}
	}
}

func (b Brief) handoffSynthesis() []Note {
	const leadBudget = 6
	var notes []Note
	for _, kind := range []string{"decision", "finding", "next", "gap"} {
		for _, n := range b.Synthesis {
			if n.Kind == kind {
				notes = append(notes, n)
				if len(notes) == leadBudget {
					return notes
				}
			}
		}
	}
	return notes
}

func (b Brief) handoffPassages(ids []int) map[int][]Passage {
	const copyBudget = 2
	opened := make(map[int][]Passage, len(ids))
	for _, n := range slices.Backward(b.Notes) {
		if n.Passage == nil || len(n.Cites) != 1 || !slices.Contains(ids, n.Cites[0]) {
			continue
		}
		id, p := n.Cites[0], *n.Passage
		if len(opened[id]) >= copyBudget || !WebURL(p.URL) ||
			strings.TrimSpace(p.Location) == "" || strings.TrimSpace(p.Text) == "" {
			continue
		}
		if !slices.ContainsFunc(opened[id], func(other Passage) bool {
			return p.URL == other.URL && p.Location == other.Location
		}) {
			opened[id] = append(opened[id], p)
		}
	}
	return opened
}

func handoffURL(link string) string {
	const urlBudget = 2048
	if len(link) > urlBudget {
		return "(full URL in saved brief)"
	}
	return link
}

func (b Brief) handoffIDs(lead []Note, firstNote int) []int {
	const sourceBudget = 6
	ids := make([]int, 0, sourceBudget)
	add := func(id int) {
		if len(ids) < sourceBudget && id > 0 && id <= len(b.Sources) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	// Give each lead conclusion a source row before filling in further citations.
	for _, n := range lead {
		if slices.ContainsFunc(n.Cites, func(id int) bool { return slices.Contains(ids, id) }) {
			continue
		}
		for _, id := range n.Cites {
			before := len(ids)
			add(id)
			if len(ids) > before {
				break
			}
		}
	}
	for _, n := range lead {
		for _, id := range n.Cites {
			add(id)
		}
	}
	// Later queries can repeat earlier leads. Prefer their newly numbered sources.
	for i, s := range slices.Backward(b.Searches) {
		matches := s.SourceIDs
		if i > 0 {
			matches = slices.Clone(matches)
			slices.SortFunc(matches, func(a, b int) int { return b - a })
		}
		for _, id := range matches {
			add(id)
		}
		if len(ids) == sourceBudget {
			return ids
		}
	}
	for _, note := range slices.Backward(b.Notes[firstNote:]) {
		for _, id := range note.Cites {
			add(id)
		}
	}
	for i := max(0, len(b.Sources)-sourceBudget); i < len(b.Sources); i++ {
		add(i + 1)
	}
	return ids
}

package research

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// providerManual marks a source the user linked by hand.
const providerManual = "manual"

var sections = []struct{ kind, title string }{
	{"context", "Project context"}, {"finding", "Findings"}, {"decision", "Decision"},
	{"next", "Next experiment"}, {"gap", "Open questions"}, {"passage", "Read passages"},
	{"legacy-passage", "Unverified earlier notes"},
}

func (b *Brief) AddNote(kind, text string, cites []string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("supply the note text after --")
	}
	if !slices.Contains([]string{"context", "finding", "decision", "next", "gap"}, kind) {
		return errors.New("--kind must be context, finding, decision, next or gap")
	}
	n := Note{Kind: kind, Text: text}
	sources := b.Sources
	for _, ref := range cites {
		i, err := strconv.Atoi(ref)
		if err != nil {
			if !WebURL(ref) {
				return fmt.Errorf("invalid citation %q (use a source number or HTTP URL)", ref)
			}
			i = slices.IndexFunc(sources, func(s Source) bool { return s.URL == ref }) + 1
			if i == 0 {
				u, _ := url.Parse(ref)
				sources = append(sources, Source{Provider: providerManual, Kind: "source", Title: u.Host, URL: ref})
				i = len(sources)
			}
		}
		if i < 1 || i > len(sources) {
			return fmt.Errorf("unknown source %d", i)
		}
		if !slices.Contains(n.Cites, i) {
			n.Cites = append(n.Cites, i)
		}
	}
	for _, prev := range b.Notes {
		if prev.Kind == n.Kind && prev.Text == n.Text && slices.Equal(prev.Cites, n.Cites) {
			return nil
		}
	}
	b.Sources = sources
	b.Notes = append(b.Notes, n)
	return nil
}

// AddPassage records the original actually opened for a numbered search lead.
func (b *Brief) AddPassage(id int, p Passage) error {
	if id < 1 || id > len(b.Sources) {
		return fmt.Errorf("unknown source %d", id)
	}
	if !WebURL(p.URL) || strings.TrimSpace(p.Location) == "" || strings.TrimSpace(p.Text) == "" {
		return errors.New("retrieved evidence needs a public URL, locator and text")
	}
	for _, n := range b.Notes {
		if n.Passage != nil && slices.Equal(n.Cites, []int{id}) && *n.Passage == p {
			return nil
		}
	}
	n := Note{Kind: "passage", Text: p.Location + " · " + p.Text, Cites: []int{id}, Passage: &p}
	b.Notes = append(b.Notes, n)
	return nil
}

func (n Note) displayKind() string {
	if n.Kind == "passage" && n.Passage == nil {
		return "legacy-passage"
	}
	return n.Kind
}

// dateMeaning says what a source's date means, which depends on its provider:
// a typed value, so no caller compares provider names.
type dateMeaning int

const (
	datePublished dateMeaning = iota
	datePushed
	dateRecordUpdated
	dateEstimated
)

var providerDateMeaning = map[string]dateMeaning{
	"github": datePushed, "ietf": dateRecordUpdated, "govuk": dateRecordUpdated,
	"tavily": dateEstimated, "tavily-account": dateEstimated,
}

func (m dateMeaning) phrase() string {
	switch m {
	case datePushed:
		return "pushed"
	case dateRecordUpdated:
		return "record updated"
	case dateEstimated:
		return "estimated publication or update"
	}
	return "published"
}

func (s Source) label() string {
	if s.Provider == providerManual {
		return "linked source"
	}
	label := s.Provider + " " + s.Kind
	if s.Date != "" {
		label += " · " + providerDateMeaning[s.Provider].phrase() + " " + s.Date
	}
	if s.Method != "" {
		label += " · via " + s.Method
	}
	return label
}

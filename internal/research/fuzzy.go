package research

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func words(text string) []string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKD.String(text))
	return strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '#' && r != '+'
	})
}

// oneEdit also accepts an adjacent transposition, a common typing error.
func oneEdit(a, b []rune) bool {
	if len(a) > len(b) {
		return oneEdit(b, a)
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if i == len(a) {
		return true
	}
	if len(a) != len(b) {
		return slices.Equal(a[i:], b[i+1:])
	}
	return slices.Equal(a[i+1:], b[i+1:]) ||
		i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && slices.Equal(a[i+2:], b[i+2:])
}

func termQuality(query, token string) int {
	switch {
	case query == token:
		return 4
	case utf8.RuneCountInString(query) < 4:
		return 0
	case strings.HasPrefix(token, query):
		return 3
	case oneEdit([]rune(query), []rune(token)):
		return 2
	default:
		return 0
	}
}

type fuzzyQuery struct {
	terms  []string
	phrase string
}

func newFuzzyQuery(text string) fuzzyQuery {
	terms := words(text)
	terms = terms[:min(len(terms), 32)]
	return fuzzyQuery{terms, strings.Join(terms, " ")}
}

// score accounts for query coverage and rewards a precise title over incidental matches.
func (q fuzzyQuery) score(text string) int {
	if len(q.terms) == 0 || text == "" {
		return 0
	}
	tokens := words(text)
	phrase := strings.Join(tokens, " ")
	if phrase == q.phrase {
		return 100
	}
	total := 0
	nearTitle := len(tokens) == len(q.terms)
	for i, term := range q.terms {
		if nearTitle && termQuality(term, tokens[i]) < 2 {
			nearTitle = false
		}
		best := 0
		for _, token := range tokens {
			best = max(best, termQuality(term, token))
			if best == 4 {
				break
			}
		}
		total += best
	}
	score := total * 12 / len(q.terms)
	if nearTitle {
		score += 42
	}
	if strings.Contains(" "+phrase+" ", " "+q.phrase+" ") {
		score += 12
	}
	return score
}

// Match keeps its citation number from the brief, even when returned out of order.
type Match struct {
	Citation   int    `json:"citation"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Provider   string `json:"provider"`
	Preview    string `json:"preview,omitempty"`
	Provenance string `json:"provenance"`
	Location   string `json:"location,omitempty"`
	PassageURL string `json:"passage_url,omitempty"`
}

// Matches ranks saved evidence without fetching URLs or changing the brief.
func (b Brief) Matches(terms string, limit int) []Match {
	q := newFuzzyQuery(terms)
	type ranked struct {
		match Match
		score int
	}
	var results []ranked
	passages := make(map[int][]*Passage)
	for _, n := range b.Notes {
		if n.Passage != nil {
			for _, id := range n.Cites {
				passages[id] = append(passages[id], n.Passage)
			}
		}
	}
	for i, s := range b.Sources {
		m := Match{Citation: i + 1, Title: s.Title, URL: s.URL, Provider: s.Provider, Preview: s.Summary, Provenance: "title"}
		if m.Preview != "" {
			m.Provenance = "index summary"
		}
		titleScore := q.score(s.Title)
		bodyScore := q.score(s.Summary)
		for _, p := range passages[i+1] {
			score := q.score(p.Text)
			if score > bodyScore || score == bodyScore && m.PassageURL == "" {
				bodyScore = score
				m.Provenance, m.Preview, m.Location, m.PassageURL = "retrieved passage", p.Text, p.Location, p.URL
			}
		}
		if score := max(titleScore*2, bodyScore); score > 0 {
			results = append(results, ranked{m, score})
		}
	}
	slices.SortStableFunc(results, func(a, b ranked) int { return cmp.Compare(b.score, a.score) })
	n := min(len(results), max(0, limit))
	out := make([]Match, 0, n)
	for _, v := range results[:n] {
		out = append(out, v.match)
	}
	return out
}

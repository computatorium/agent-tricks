// Package research discovers public sources and keeps the evidence for one project question.
package research

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

type Source struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Date     string `json:"date,omitempty"`
	Summary  string `json:"summary,omitempty"`
	// Method is how the result was retrieved: api, page or cache.
	Method string `json:"method,omitempty"`
}

type Search struct {
	Query     string   `json:"query"`
	Providers []string `json:"providers"`
	Requested []string `json:"requested_sources,omitempty"`
	Since     string   `json:"since,omitempty"`
	Until     string   `json:"until,omitempty"`
	Searched  string   `json:"searched"`
	Issues    []string `json:"issues,omitempty"`
	SourceIDs []int    `json:"source_ids"`
	Origin    string   `json:"origin,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	Cache     []string `json:"cache,omitempty"`
	Automatic bool     `json:"automatic,omitempty"`
	// Mix says why these groups were searched when no source was named.
	Mix    string     `json:"mix,omitempty"`
	Scrape ScrapeMode `json:"scrape,omitempty"`
}

type Note struct {
	Text    string   `json:"text"`
	Kind    string   `json:"kind"`
	Cites   []int    `json:"cites,omitempty"`
	Passage *Passage `json:"passage,omitempty"`
}

type Brief struct {
	ID             string   `json:"id"`
	Question       string   `json:"question"`
	Searches       []Search `json:"searches"`
	Sources        []Source `json:"sources"`
	Notes          []Note   `json:"notes,omitempty"`
	Synthesis      []Note   `json:"synthesis,omitempty"`
	SearchTemplate *Search  `json:"search_template,omitempty"`
	Clarification  string   `json:"clarification,omitempty"`
}

// Append records the matching source numbers and preserves existing citations.
func (b *Brief) Append(search Search, found []Source) []int {
	return b.AppendLimited(search, found, len(found))
}

// AppendLimited applies the limit to new sources while recording repeats from the query.
func (b *Brief) AppendLimited(search Search, found []Source, limit int) []int {
	known := make(sourceNumbers, len(b.Sources))
	for i, s := range b.Sources {
		known.number(s, i+1)
	}
	search.SourceIDs = make([]int, 0, len(found))
	seen := make(map[int]bool)
	for _, s := range found {
		next := 0
		if limit > 0 {
			next = len(b.Sources) + 1
		}
		id := known.number(s, next)
		if id == 0 {
			continue
		}
		if id > len(b.Sources) {
			b.Sources = append(b.Sources, s)
			limit--
		}
		if !seen[id] {
			search.SourceIDs = append(search.SourceIDs, id)
			seen[id] = true
		}
	}
	b.Searches = append(b.Searches, search)
	return search.SourceIDs
}

type numberedSource struct {
	id    int
	title string
}
type sourceNumbers map[string]numberedSource

// number returns an existing ID or assigns next. Zero requests a lookup only.
func (seen sourceNumbers) number(s Source, next int) int {
	key, mirror := sourceKeys(s.URL)
	if entry, ok := seen[key]; ok {
		return entry.id
	}
	if entry, ok := seen[mirror]; mirror != "" && ok && s.Title != "" && strings.EqualFold(entry.title, s.Title) {
		return entry.id
	}
	if next > 0 {
		seen[key] = numberedSource{next, s.Title}
	}
	return next
}

func sourceKeys(raw string) (string, string) {
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	if id := workIdentifier(u); id != "" {
		return id, ""
	}
	// Use a document key for discovery. The source keeps its original link for citation.
	u.Host = strings.ToLower(u.Host)
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		u.Host, _, _ = net.SplitHostPort(u.Host)
		if strings.Contains(u.Host, ":") {
			u.Host = "[" + u.Host + "]"
		}
	}
	if u.Scheme == "http" && u.Port() == "" {
		u.Scheme = "https"
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if anchor, _, ok := strings.Cut(u.Fragment, ":~:"); ok {
		u.Fragment, u.RawFragment = anchor, ""
	}
	if params, err := url.ParseQuery(u.RawQuery); err == nil {
		changed := false
		for k := range params {
			name := strings.ToLower(k)
			if strings.HasPrefix(name, "utm_") || name == "fbclid" || name == "gclid" {
				delete(params, k)
				changed = true
			}
		}
		if changed {
			u.RawQuery = params.Encode()
		}
	}
	key := u.String()
	if u.Scheme != "https" || u.Port() != "" || net.ParseIP(u.Hostname()) != nil || !strings.Contains(u.Host, ".") {
		return key, ""
	}
	// Merge www and apex hits only when their titles also agree.
	if apex, ok := strings.CutPrefix(u.Host, "www."); ok {
		u.Host = apex
	} else {
		u.Host = "www." + u.Host
	}
	return key, u.String()
}

const MaxResults = 20

// SearchOptions are what a search needs beyond its question and sources.
type SearchOptions struct {
	// Scrape is research.scrape; the zero value means the default, open.
	Scrape ScrapeMode
}

func NewSearch(query string, providers []string, since, until string) (Search, error) {
	return NewSearchWith(query, providers, since, until, SearchOptions{})
}

// NewSearchWith uses the requested sources or selects a mix for the question.
// The scrape policy limits which page sources can run.
func NewSearchWith(query string, providers []string, since, until string, opts SearchOptions) (Search, error) {
	if opts.Scrape == "" {
		opts.Scrape = ScrapeOpen
	}
	s := Search{Scrape: opts.Scrape, Query: strings.TrimSpace(query), Requested: slices.Clone(providers), Since: since, Until: until, Searched: time.Now().UTC().Format(time.DateOnly)}
	if s.Query == "" {
		return s, errors.New("supply search terms or a question")
	}
	for _, day := range []string{since, until} {
		if day != "" {
			if _, err := time.Parse(time.DateOnly, day); err != nil {
				return s, fmt.Errorf("use YYYY-MM-DD for the search date %q", day)
			}
		}
	}
	if since != "" && until != "" && since > until {
		return s, errors.New("--since must fall on or before --until")
	}
	if len(providers) == 0 {
		s.Automatic = true
		mix := ChooseMix(s.Query)
		providers = automaticSources(mix, opts.Scrape)
		s.Mix = mix.reasonFor(providers)
	}
	for _, group := range providers {
		for p := range strings.SplitSeq(group, ",") {
			p = strings.TrimSpace(p)
			if selector, ok := groupSelector(p); ok {
				for _, idx := range Indexes {
					if !idx.inGroup(selector) || !idx.Runs(opts.Scrape) {
						continue
					}
					if !slices.Contains(s.Providers, idx.Name) {
						s.Providers = append(s.Providers, idx.Name)
					}
				}
				continue
			}
			idx, ok := indexNamed(p)
			if !ok {
				return s, fmt.Errorf("unknown research source %q (use ax research sources)", p)
			}
			if !idx.Runs(opts.Scrape) {
				return s, fmt.Errorf("research.scrape=%s disables source %q", opts.Scrape, p)
			}
			if !slices.Contains(s.Providers, p) {
				s.Providers = append(s.Providers, p)
			}
		}
	}
	// One account must never retry the same investigation against the anonymous pool.
	if slices.Contains(s.Providers, "tavily-account") {
		s.Providers = slices.DeleteFunc(s.Providers, func(p string) bool { return p == "tavily" })
	}
	return s, nil
}

func WebURL(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, " \t\r\n\\<>")
}

func excerpt(s string, max int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max])) + "…"
}

// Find asks each index for its best matches before applying a modest recency boost.
func Find(ctx context.Context, client *http.Client, s Search, limit int) (Search, []Source, error) {
	s, found, err := FindCandidates(ctx, client, s, limit, 0)
	if err != nil {
		return s, nil, err
	}
	return s, found[:min(limit, len(found))], nil
}

// FindCandidates returns the ranked batch so follow-ups can limit new sources under the brief lock.
func FindCandidates(ctx context.Context, client *http.Client, s Search, limit, known int) (Search, []Source, error) {
	if limit < 1 || limit > MaxResults {
		return s, nil, fmt.Errorf("--limit must be between 1 and %d", MaxResults)
	}
	if client == nil {
		client = sharedClient()
	}
	// Bound follow-up lookahead for long-lived briefs.
	count := min(100, max(12, limit+known))
	budget := 12 * time.Second
	// A targeted Library of Congress request pays the library's five-second
	// crawl delay before its catalog can start returning results.
	if !s.Automatic && len(s.Providers) == 1 && s.Providers[0] == "loc" {
		budget = 30 * time.Second
	}
	deadline := time.Now().Add(budget)
	firstDeadline := deadline
	if s.Automatic {
		// Leave four seconds for remaining indexes if the first wave returns no hits.
		firstDeadline = deadline.Add(-4 * time.Second)
	}
	first, found, firstErr := findIndexes(ctx, client, s, count, limit+known, firstDeadline)
	if !s.Automatic || len(found) > 0 || ctx.Err() != nil {
		return first, found, firstErr
	}
	extra := s
	extra.Providers = nil
	mix := ChooseMix(s.Query)
	for _, idx := range Indexes {
		if !slices.Contains(s.Providers, idx.Name) && mix.Contains(idx.Group) && idx.inGroup("all") && idx.Runs(s.Scrape) {
			extra.Providers = append(extra.Providers, idx.Name)
		}
	}
	if len(extra.Providers) == 0 {
		return first, found, firstErr
	}
	next, found, nextErr := findIndexes(ctx, client, extra, count, limit+known, deadline)
	first.Providers = append(first.Providers, next.Providers...)
	first.Issues = append(first.Issues, next.Issues...)
	first.Cache = append(first.Cache, next.Cache...)
	if ctx.Err() != nil {
		return first, nil, ctx.Err()
	}
	if firstErr != nil && nextErr != nil {
		return first, nil, errors.Join(firstErr, nextErr)
	}
	return first, found, nil
}

type indexBatch struct {
	index int
	items []Source
	cache []string
	err   error
}

// An exact or one-edit title is strong enough to shorten a search for an encyclopedia entry.
func matchesArticleTitle(query []string, title string) bool {
	terms := words(title)
	if len(query) == 0 || len(terms) != len(query) {
		return false
	}
	for i, term := range query {
		if term != terms[i] && (len([]rune(term)) < 4 || !oneEdit([]rune(term), []rune(terms[i]))) {
			return false
		}
	}
	return true
}

// groupSelector reads "all", "general", a group name or "group:NAME". A source
// of the same name wins over a bare group name, so the SearXNG source "web"
// keeps working; "group:web" names the group.
func groupSelector(p string) (string, bool) {
	if name, ok := strings.CutPrefix(p, "group:"); ok {
		_, err := ParseGroup(name)
		return strings.ToLower(strings.TrimSpace(name)), err == nil
	}
	if slices.ContainsFunc(Indexes, func(i Index) bool { return i.Name == p }) {
		return "", false
	}
	_, err := ParseGroup(p)
	return strings.ToLower(p), p == "all" || p == "general" || err == nil
}

// automaticSources includes one optional specialist when a selected group has no automatic index.
func automaticSources(mix Mix, scrape ScrapeMode) []string {
	var names []string
	for _, group := range mix.Groups {
		var selected []string
		var specialist string
		for _, idx := range Indexes {
			if idx.Group != group || !idx.inGroup("all") || !idx.Runs(scrape) {
				continue
			}
			if idx.Availability == Automatic {
				selected = append(selected, idx.Name)
			} else if specialist == "" {
				specialist = idx.Name
			}
		}
		if len(selected) == 0 && specialist != "" {
			selected = append(selected, specialist)
		}
		names = append(names, selected...)
	}
	return names
}

var arxivVersion = regexp.MustCompile(`v\d+$`)

// workIdentifier names a paper by its DOI or arXiv number, so the same work
// found through a publisher link, doi.org and arXiv counts once.
func workIdentifier(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	path := strings.TrimPrefix(u.Path, "/")
	switch {
	case host == "doi.org" || host == "dx.doi.org":
		if strings.HasPrefix(path, "10.") {
			return "doi:" + strings.ToLower(path)
		}
	case host == "arxiv.org" || strings.HasSuffix(host, ".arxiv.org"):
		for _, prefix := range []string{"abs/", "pdf/", "html/"} {
			if id, ok := strings.CutPrefix(path, prefix); ok {
				return "arxiv:" + strings.ToLower(arxivVersion.ReplaceAllString(strings.TrimSuffix(id, ".pdf"), ""))
			}
		}
	}
	return ""
}

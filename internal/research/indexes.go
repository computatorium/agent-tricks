package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Availability says when a source is searched: one of three states, not two
// booleans that could contradict each other.
type Availability int

const (
	// Optional sources can fill gaps in the automatic mix or be selected explicitly.
	Optional Availability = iota
	// Automatic sources take priority within each selected group.
	Automatic
	// ExplicitOnly sources have service availability, licensing, billing or
	// deployment considerations, so they run only when named.
	ExplicitOnly
)

// Endpoint is a host, matched with its subdomains, and an optional path prefix.
type Endpoint struct {
	Host string
	Path string
}

func (e Endpoint) matches(u *url.URL) bool {
	host := u.Hostname()
	return (host == e.Host || strings.HasSuffix(host, "."+e.Host)) && strings.HasPrefix(u.EscapedPath(), e.Path)
}

// Index is one searchable source. The transport takes its politeness class
// from these fields for registered endpoints.
type Index struct {
	Name         string
	Description  string
	Availability Availability
	Group        Group
	Method       Method
	// Endpoints are the addresses the adapter calls.
	Endpoints []Endpoint
	// Hosts are other hosts the source's results point to; they get the same
	// spacing but no classification.
	Hosts []string
	// Spacing is the least time between two requests to the endpoints' hosts; zero means the default.
	Spacing time.Duration
	// Robots makes the transport read robots.txt before the first call.
	Robots bool
	// NoCache keeps responses out of the shared metadata cache.
	NoCache bool
	// Automation says the engine's own rules permit automated reading of its
	// results path; research.scrape=open runs only page rows that say so.
	Automation bool
	search     func(context.Context, *http.Client, Search, int) ([]Source, error)
}

// Scope names where the source applies: "default", "explicit" or its group.
func (i Index) Scope() string {
	switch i.Availability {
	case Automatic:
		return "default"
	case ExplicitOnly:
		return "explicit"
	}
	return i.Group.String()
}

// MarshalJSON keeps the published shape and adds the retrieval method.
func (i Index) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Default     bool   `json:"default"`
		Group       string `json:"group"`
		Method      string `json:"method"`
		Explicit    bool   `json:"explicit_only,omitempty"`
	}{i.Name, i.Description, i.Availability == Automatic, i.Group.String(), i.Method.String(), i.Availability == ExplicitOnly})
}

// inGroup reports whether a selector ("all", "general" or a group name) picks
// the source without naming it.
func (i Index) inGroup(selector string) bool {
	if i.Name == "tavily" && strings.TrimSpace(os.Getenv("TAVILY_API_KEY")) != "" {
		return false
	}
	if i.Availability == ExplicitOnly {
		return false
	}
	switch selector {
	case "all":
		return true
	case "general":
		return slices.Contains(generalGroups, i.Group)
	}
	g, err := ParseGroup(selector)
	return err == nil && i.Group == g
}

// indexFor finds the row whose endpoints cover a request address.
func indexFor(u *url.URL) (Index, bool) {
	for _, idx := range Indexes {
		for _, e := range idx.Endpoints {
			if e.matches(u) {
				return idx, true
			}
		}
	}
	return Index{}, false
}

// hostSpacing is the longest spacing any row asks for the host.
func hostSpacing(host string) time.Duration {
	var gap time.Duration
	for _, idx := range Indexes {
		for _, e := range idx.Endpoints {
			if host == e.Host || strings.HasSuffix(host, "."+e.Host) {
				gap = max(gap, idx.Spacing)
			}
		}
		for _, h := range idx.Hosts {
			if host == h || strings.HasSuffix(host, "."+h) {
				gap = max(gap, idx.Spacing)
			}
		}
	}
	return gap
}

// Indexes is the one table of sources: the core rows below, then the keyless
// API rows and the results-page rows from their own tables.
var Indexes = slices.Concat(coreIndexes, apiIndexes, pageIndexes)

var coreIndexes = []Index{
	{Name: "arxiv", Description: "arXiv papers and preprints", Availability: Automatic, Group: GroupPapers, Endpoints: []Endpoint{{"export.arxiv.org", "/api/query"}}, Hosts: []string{"arxiv.org"}, Spacing: 3 * time.Second},
	{Name: "github", Description: "Public GitHub repositories and upstream implementations", Availability: Automatic, Group: GroupCode, Endpoints: []Endpoint{{"api.github.com", "/search/repositories"}}},
	{Name: "openalex", Description: "OpenAlex open-access papers across disciplines", Availability: ExplicitOnly, Group: GroupPapers, Endpoints: []Endpoint{{"api.openalex.org", "/works"}}, Hosts: []string{"api.openalex.org"}, Spacing: time.Second},
	{Name: "preprints", Description: "OpenAlex open-access preprints", Availability: ExplicitOnly, Group: GroupPapers},
	{Name: "crossref", Description: "Crossref posted works, including preprints and working papers", Availability: Optional, Group: GroupPapers, Endpoints: []Endpoint{{"api.crossref.org", "/works"}}, search: searchCrossref},
	{Name: "datacite", Description: "DataCite datasets, software, and repository deposits including Zenodo", Availability: Optional, Group: GroupPapers, Endpoints: []Endpoint{{"api.datacite.org", "/dois"}}, search: searchDataCite},
	{Name: "europepmc", Description: "Europe PMC open full text in the life sciences", Availability: Optional, Group: GroupPapers, Endpoints: []Endpoint{{"www.ebi.ac.uk", "/europepmc/webservices/rest/search"}}, NoCache: true, search: searchEuropePMC},
	{Name: "ietf", Description: "IETF specifications and Internet-Drafts", Availability: Optional, Group: GroupStandards, Endpoints: []Endpoint{{"datatracker.ietf.org", "/api/v1/doc/document/"}}, search: searchIETF},
	{Name: "govuk", Description: "GOV.UK services, guidance, policy and statistics", Availability: Optional, Group: GroupGovernment, Endpoints: []Endpoint{{"www.gov.uk", "/api/search.json"}}, Robots: true, search: searchGovUK},
	{Name: "loc", Description: "US Library of Congress books and historical publications", Availability: Optional, Group: GroupReference, Hosts: []string{"www.loc.gov"}, Spacing: 5 * time.Second, Robots: true, NoCache: true, search: searchLOC},
	{Name: "wellcome", Description: "Wellcome Collection online library and museum records", Availability: Optional, Group: GroupReference, Spacing: time.Second, Endpoints: []Endpoint{{"api.wellcomecollection.org", ""}}, Robots: true, NoCache: true, search: searchWellcome},
	{Name: "harvard", Description: "Harvard Library catalog and bibliographic records", Availability: Optional, Group: GroupReference, Spacing: time.Second, Endpoints: []Endpoint{{"api.lib.harvard.edu", ""}}, Robots: true, NoCache: true, search: searchHarvard},
	{Name: "semantic", Description: "OpenAlex embedding search for open-access papers; metered free allowance", Availability: ExplicitOnly, Group: GroupPapers, search: searchSemantic},
	{Name: "tavily", Description: "General web search through the free keyless Tavily API", Availability: Automatic, Group: GroupWeb, search: searchTavily},
	{Name: "tavily-account", Description: "Tavily account search; explicitly uses TAVILY_API_KEY and account credits", Availability: ExplicitOnly, Group: GroupWeb, search: searchTavilyAccount},
	{Name: "mwmbl", Description: "Independent web index; noncommercial CC BY-NC-SA 4.0 results", Availability: ExplicitOnly, Group: GroupWeb, Endpoints: []Endpoint{{"api.mwmbl.org", "/search"}}, Spacing: time.Second, NoCache: true, search: searchMwmbl},
	{Name: "mojeek", Description: "Mojeek Web Search; requires MOJEEK_API_KEY and a plan with storage rights", Availability: ExplicitOnly, Group: GroupWeb, search: searchMojeek},
	{Name: "web", Description: "SearXNG JSON search (set AX_SEARXNG_URL; optional AX_SEARXNG_ENGINES)", Availability: ExplicitOnly, Group: GroupWeb, search: searchWeb},
}

func additionalIndex(ctx context.Context, client *http.Client, name string, s Search, count int) ([]Source, error) {
	for _, idx := range Indexes {
		if idx.Name == name && idx.search != nil {
			return idx.search(ctx, client, s, count)
		}
	}
	return nil, fmt.Errorf("unknown research source %q", name)
}

func searchCrossref(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	filter := "type:posted-content"
	if s.Since != "" {
		filter += ",from-pub-date:" + s.Since
	}
	if s.Until != "" {
		filter += ",until-pub-date:" + s.Until
	}
	var page struct {
		Message struct {
			Items []struct {
				Title     []string
				URL       string
				Published struct {
					Parts [][]int `json:"date-parts"`
				}
			}
		}
	}
	err := indexJSON(ctx, client, "https://api.crossref.org/works", url.Values{"query.bibliographic": {s.Query}, "filter": {filter}, "rows": {strconv.Itoa(count)}, "select": {"title,URL,published"}}, &page)
	if err != nil {
		return nil, err
	}
	if page.Message.Items == nil {
		return nil, errors.New("missing Crossref results")
	}
	var sources []Source
	for _, v := range page.Message.Items {
		if len(v.Title) == 0 {
			continue
		}
		var date string
		if len(v.Published.Parts) > 0 {
			for i, n := range v.Published.Parts[0] {
				if i == 0 {
					date = strconv.Itoa(n)
				} else if i < 3 {
					date += fmt.Sprintf("-%02d", n)
				}
			}
		}
		sources = append(sources, Source{Provider: "crossref", Kind: "posted work", Title: plainMetadata(v.Title[0]), URL: v.URL, Date: date})
	}
	return sources, nil
}

func searchDataCite(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	var page struct {
		Data []struct {
			Attributes struct {
				Titles              []struct{ Title string }
				URL, DOI, Published string
				PublicationYear     int
				Types               struct{ ResourceTypeGeneral string }
			}
		}
	}
	query := s.Query
	if s.Since != "" || s.Until != "" {
		start, end := "*", "*"
		if s.Since != "" {
			start = s.Since[:4]
		}
		if s.Until != "" {
			end = s.Until[:4]
		}
		query = "(" + query + ") AND publicationYear:[" + start + " TO " + end + "]"
	}
	err := indexJSON(ctx, client, "https://api.datacite.org/dois", url.Values{"query": {query}, "page[size]": {strconv.Itoa(count)}, "fields[dois]": {"titles,url,doi,published,publicationYear,types"}}, &page)
	if err != nil {
		return nil, err
	}
	if page.Data == nil {
		return nil, errors.New("missing DataCite results")
	}
	var sources []Source
	for _, item := range page.Data {
		v := item.Attributes
		if len(v.Titles) == 0 {
			continue
		}
		link := v.URL
		if !WebURL(link) && v.DOI != "" {
			link = "https://doi.org/" + v.DOI
		}
		date := dateOnly(v.Published)
		if date == "" && v.PublicationYear > 0 {
			date = strconv.Itoa(v.PublicationYear)
		}
		sources = append(sources, Source{Provider: "datacite", Kind: strings.ToLower(v.Types.ResourceTypeGeneral), Title: v.Titles[0].Title, URL: link, Date: date})
	}
	return sources, nil
}

func searchEuropePMC(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	query := "(" + s.Query + ") AND OPEN_ACCESS:Y"
	if s.Since != "" || s.Until != "" {
		start, end := "1000-01-01", "9999-12-31"
		if s.Since != "" {
			start = s.Since
		}
		if s.Until != "" {
			end = s.Until
		}
		query += " AND FIRST_PDATE:[" + start + " TO " + end + "]"
	}
	var page struct {
		ResultList struct {
			Result []struct {
				Title, FirstPublicationDate string
				FullTextURLList             struct {
					FullTextURL []struct{ AvailabilityCode, DocumentStyle, URL string }
				}
			}
		}
	}
	err := indexJSON(ctx, client, "https://www.ebi.ac.uk/europepmc/webservices/rest/search", url.Values{"query": {query}, "format": {"json"}, "pageSize": {strconv.Itoa(count)}, "resultType": {"core"}}, &page)
	if err != nil {
		return nil, err
	}
	if page.ResultList.Result == nil {
		return nil, errors.New("missing Europe PMC results")
	}
	var sources []Source
	for _, v := range page.ResultList.Result {
		var link string
		for _, f := range v.FullTextURLList.FullTextURL {
			if f.AvailabilityCode == "OA" && WebURL(f.URL) {
				link = f.URL
				if f.DocumentStyle == "html" {
					break
				}
			}
		}
		if link != "" {
			sources = append(sources, Source{Provider: "europepmc", Kind: "open paper", Title: plainMetadata(v.Title), URL: link, Date: dateOnly(v.FirstPublicationDate)})
		}
	}
	return sources, nil
}

func searchIETF(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	var page struct {
		Objects []struct{ Name, Title, Abstract, Time string }
	}
	q := url.Values{"title__icontains": {s.Query}, "type__slug__in": {"draft,rfc"}, "limit": {strconv.Itoa(count)}}
	if s.Since != "" {
		q.Set("time__gte", s.Since)
	}
	if s.Until != "" {
		q.Set("time__lte", s.Until+"T23:59:59.999999Z")
	}
	err := indexJSON(ctx, client, "https://datatracker.ietf.org/api/v1/doc/document/", q, &page)
	if err != nil {
		return nil, err
	}
	if page.Objects == nil {
		return nil, errors.New("missing IETF results")
	}
	var sources []Source
	for _, v := range page.Objects {
		if !strings.HasPrefix(v.Name, "draft-") && !strings.HasPrefix(v.Name, "rfc") {
			continue
		}
		sources = append(sources, Source{Provider: "ietf", Kind: "specification record", Title: v.Title, URL: "https://datatracker.ietf.org/doc/" + url.PathEscape(v.Name) + "/", Date: dateOnly(v.Time), Summary: v.Abstract})
	}
	return sources, nil
}

// searxSearchKey marks the one request searchWeb makes to the SearXNG instance
// the user configured, so the transport paces it as an API call.
type searxSearchKey struct{}

func searxSearchRequest(req *http.Request) bool {
	return req.Context().Value(searxSearchKey{}) == true && req.Method == http.MethodGet &&
		req.URL.Scheme == "https" && strings.HasSuffix(req.URL.Path, "/search")
}

func searchWeb(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	ep := strings.TrimSpace(os.Getenv("AX_SEARXNG_URL"))
	u, err := url.Parse(ep)
	if err != nil || !WebURL(ep) || u.Scheme != "https" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("web search needs AX_SEARXNG_URL set to a public HTTPS SearXNG base URL")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/search"
	ctx = context.WithValue(ctx, searxSearchKey{}, true)
	var page struct {
		Results []struct{ Title, URL, PublishedDate string }
	}
	params := url.Values{"q": {s.Query}, "format": {"json"}}
	if engines := strings.TrimSpace(os.Getenv("AX_SEARXNG_ENGINES")); engines != "" {
		params.Set("engines", engines)
	}
	if err = indexJSON(ctx, client, u.String(), params, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing public SearXNG JSON results")
	}
	var sources []Source
	for _, v := range page.Results[:min(count, len(page.Results))] {
		sources = append(sources, Source{Provider: "web", Kind: "web result", Title: v.Title, URL: v.URL, Date: dateOnly(v.PublishedDate)})
	}
	return sources, nil
}

func indexJSON(ctx context.Context, client *http.Client, endpoint string, q url.Values, dst any) error {
	data, err := get(ctx, client, endpoint, q, "application/json")
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func plainMetadata(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return s
	}
	z := html.NewTokenizer(strings.NewReader(s))
	var result []string
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.Join(result, " ")
		case html.TextToken:
			result = append(result, string(z.Text()))
		}
	}
}

// Coarse publication dates qualify only when the whole known interval lies inside the requested window.
func inDateRange(date, since, until string) bool {
	if since == "" && until == "" {
		return true
	}
	if date == "" {
		return false
	}
	lo, hi := date, date
	switch len(date) {
	case 4:
		if _, err := time.Parse("2006", date); err != nil {
			return false
		}
		lo = date + "-01-01"
		hi = date + "-12-31"
	case 7:
		month, err := time.Parse("2006-01", date)
		if err != nil {
			return false
		}
		lo = month.Format(time.DateOnly)
		hi = month.AddDate(0, 1, -1).Format(time.DateOnly)
	case len(time.DateOnly):
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return false
		}
	default:
		return false
	}
	return (since == "" || lo >= since) && (until == "" || hi <= until)
}

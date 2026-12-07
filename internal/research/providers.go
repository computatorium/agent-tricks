package research

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func findProvider(ctx context.Context, client *http.Client, provider string, s Search, count int) ([]Source, error) {
	switch provider {
	case "arxiv":
		return findArxiv(ctx, client, provider, s, count)
	case "github":
		return findGitHub(ctx, client, provider, s, count)
	case "openalex", "preprints":
		return findOpenAlex(ctx, client, provider, s, count)
	default:
		return additionalIndex(ctx, client, provider, s, count)
	}
}

func findArxiv(ctx context.Context, client *http.Client, provider string, s Search, count int) ([]Source, error) {
	size := strconv.Itoa(count)
	terms := strings.FieldsFunc(s.Query, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("+#.-", r))
	})
	if len(terms) == 0 {
		return nil, errors.New("arXiv needs a searchable term")
	}
	for i, t := range terms {
		terms[i] = "all:\"" + t + "\""
	}
	query := strings.Join(terms, " AND ")
	if s.Since != "" || s.Until != "" {
		since, until := s.Since, s.Until
		if since == "" {
			since = "0001-01-01"
		}
		if until == "" {
			until = "9999-12-31"
		}
		query += " AND submittedDate:[" + strings.ReplaceAll(since, "-", "") + "0000 TO " + strings.ReplaceAll(until, "-", "") + "2359]"
	}
	data, err := get(ctx, client, "https://export.arxiv.org/api/query", url.Values{"search_query": {query}, "max_results": {size}, "sortBy": {"relevance"}, "sortOrder": {"descending"}}, "application/atom+xml")
	if err != nil {
		return nil, err
	}
	var feed struct {
		XMLName xml.Name `xml:"feed"`
		Papers  []struct {
			ID        string `xml:"id"`
			Title     string `xml:"title"`
			Published string `xml:"published"`
			Summary   string `xml:"summary"`
		} `xml:"entry"`
	}
	if err = xml.Unmarshal(data, &feed); err != nil {
		return nil, err
	}
	var found []Source
	for _, paper := range feed.Papers {
		if strings.Contains(paper.ID, "/api/errors") {
			return nil, fmt.Errorf("arXiv rejected the query: %s", excerpt(paper.Summary, 160))
		}
		id := strings.Replace(paper.ID, "http://arxiv.org/", "https://arxiv.org/", 1)
		found = append(found, Source{Provider: provider, Kind: "preprint", Title: paper.Title, URL: id, Date: dateOnly(paper.Published), Summary: paper.Summary})
	}
	return found, nil
}

func findGitHub(ctx context.Context, client *http.Client, provider string, s Search, count int) ([]Source, error) {
	size := strconv.Itoa(count)
	query := s.Query + " is:public"
	switch {
	case s.Since != "" && s.Until != "":
		query += " pushed:" + s.Since + ".." + s.Until
	case s.Since != "":
		query += " pushed:>=" + s.Since
	case s.Until != "":
		query += " pushed:<=" + s.Until
	}
	data, err := get(ctx, client, "https://api.github.com/search/repositories", url.Values{"q": {query}, "per_page": {size}}, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	var page struct {
		Items []struct {
			Name        string `json:"full_name"`
			URL         string `json:"html_url"`
			Pushed      string `json:"pushed_at"`
			Description string `json:"description"`
		} `json:"items"`
	}
	if err = json.Unmarshal(data, &page); err != nil {
		return nil, err
	}
	if page.Items == nil {
		return nil, errors.New("missing GitHub search results")
	}
	var found []Source
	for _, repo := range page.Items {
		found = append(found, Source{Provider: provider, Kind: "repository", Title: repo.Name, URL: repo.URL, Date: dateOnly(repo.Pushed), Summary: repo.Description})
	}
	return found, nil
}

func findOpenAlex(ctx context.Context, client *http.Client, provider string, s Search, count int) ([]Source, error) {
	size := strconv.Itoa(count)
	filter := "is_oa:true"
	if provider == "preprints" {
		filter += ",type:preprint"
	}
	if s.Since != "" {
		filter += ",from_publication_date:" + s.Since
	}
	if s.Until != "" {
		filter += ",to_publication_date:" + s.Until
	}
	params := url.Values{"filter": {filter}, "search": {s.Query}, "per_page": {size},
		"select": {"title,type,publication_date,open_access,best_oa_location"}}
	data, err := get(ctx, client, "https://api.openalex.org/works", params, "application/json")
	if err != nil {
		return nil, err
	}
	var page struct {
		Results []struct {
			Title  string
			Type   string
			Date   string `json:"publication_date"`
			Access struct {
				URL string `json:"oa_url"`
			} `json:"open_access"`
			Location struct {
				Landing string `json:"landing_page_url"`
			} `json:"best_oa_location"`
		} `json:"results"`
	}
	if err = json.Unmarshal(data, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing OpenAlex search results")
	}
	var found []Source
	for _, work := range page.Results {
		link := work.Access.URL
		if !WebURL(link) {
			link = work.Location.Landing
		}
		found = append(found, Source{Provider: provider, Kind: work.Type, Title: work.Title, URL: link, Date: dateOnly(work.Date)})
	}
	return found, nil
}

func dateOnly(s string) string {
	if len(s) >= len(time.DateOnly) {
		day := s[:len(time.DateOnly)]
		if _, err := time.Parse(time.DateOnly, day); err == nil {
			return day
		}
	}
	return ""
}

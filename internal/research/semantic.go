package research

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"
)

func searchSemantic(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	const endpoint = "https://api.openalex.org/works"
	const maxResults = 50
	if utf8.RuneCountInString(s.Query) > 2000 {
		return nil, errors.New("OpenAlex semantic search accepts up to 2,000 characters")
	}
	filter := "is_oa:true"
	if s.Since != "" || s.Until != "" {
		// Semantic search supports year bounds. Request its full result window
		// before filtering at day precision.
		count = maxResults
		filter += ",publication_year:" + semanticYears(s.Since, s.Until)
	}
	params := url.Values{
		"search.semantic": {s.Query},
		"filter":          {filter},
		"per_page":        {strconv.Itoa(min(count, maxResults))},
		"select":          {"title,type,publication_date,open_access,best_oa_location"},
	}
	if len(endpoint)+1+len(params.Encode()) > 8190 {
		return nil, errors.New("encoded OpenAlex semantic query exceeds the URL limit")
	}
	var page struct {
		Results []struct {
			Title, Type string
			Date        string `json:"publication_date"`
			Access      struct {
				Open bool   `json:"is_oa"`
				URL  string `json:"oa_url"`
			} `json:"open_access"`
			Location struct {
				Landing string `json:"landing_page_url"`
			} `json:"best_oa_location"`
		}
	}
	if err := indexJSON(ctx, client, endpoint, params, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing OpenAlex semantic search results")
	}
	var found []Source
	for _, work := range page.Results {
		date := dateOnly(work.Date)
		if !work.Access.Open || !inDateRange(date, s.Since, s.Until) {
			continue
		}
		link := work.Access.URL
		if !WebURL(link) {
			link = work.Location.Landing
		}
		if WebURL(link) {
			found = append(found, Source{Provider: "semantic", Kind: work.Type, Title: work.Title, URL: link, Date: date})
		}
	}
	return found, nil
}

// semanticYears is the publication_year filter value for the given day bounds.
func semanticYears(since, until string) string {
	switch {
	case since != "" && until != "":
		first, last := since[:4], until[:4]
		if first != last {
			return first + "-" + last
		}
		return first
	case since != "":
		year, _ := strconv.Atoi(since[:4])
		return ">" + strconv.Itoa(year-1)
	}
	year, _ := strconv.Atoi(until[:4])
	return "<" + strconv.Itoa(year+1)
}

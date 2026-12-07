package research

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func searchGovUK(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"q": {s.Query}, "count": {strconv.Itoa(count)}, "fields": {"title,link,public_timestamp"}}
	var dates []string
	if s.Since != "" {
		dates = append(dates, "from:"+s.Since)
	}
	if s.Until != "" {
		dates = append(dates, "to:"+s.Until)
	}
	if len(dates) > 0 {
		params.Set("filter_public_timestamp", strings.Join(dates, ","))
	}
	var page struct {
		Results []struct {
			Title, Link string
			Updated     string `json:"public_timestamp"`
		}
	}
	if err := indexJSON(ctx, client, "https://www.gov.uk/api/search.json", params, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing GOV.UK search results")
	}
	var found []Source
	for _, v := range page.Results {
		if !strings.HasPrefix(v.Link, "/") || strings.HasPrefix(v.Link, "//") {
			continue
		}
		found = append(found, Source{Provider: "govuk", Kind: "government guidance", Title: v.Title, URL: "https://www.gov.uk" + v.Link, Date: dateOnly(v.Updated)})
	}
	return found, nil
}

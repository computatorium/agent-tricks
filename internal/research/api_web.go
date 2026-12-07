package research

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// searchMDN covers the web platform reference; its pages carry no dates.
func searchMDN(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	if dated(s) {
		return nil, nil
	}
	var page struct {
		Documents []struct {
			Path    string `json:"mdn_url"`
			Title   string
			Summary string
		}
	}
	params := url.Values{"q": {s.Query}, "size": {strconv.Itoa(count)}, "locale": {"en-US"}}
	if err := indexJSON(ctx, client, "https://developer.mozilla.org/api/v1/search", params, &page); err != nil {
		return nil, err
	}
	if page.Documents == nil {
		return nil, errors.New("missing MDN results")
	}
	var found []Source
	for _, d := range page.Documents {
		if d.Path == "" || d.Title == "" {
			continue
		}
		found = append(found, Source{Provider: "mdn", Kind: "web platform documentation", Title: d.Title,
			URL: "https://developer.mozilla.org" + d.Path, Summary: excerpt(d.Summary, 300)})
	}
	return clip(found, count), nil
}

// searchWiby queries a small index of simple, personal, old-style pages; it gives no dates.
func searchWiby(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	if dated(s) {
		return nil, nil
	}
	var page []struct{ URL, Title, Snippet, Description string }
	if err := indexJSON(ctx, client, "https://wiby.me/json/", url.Values{"q": {s.Query}}, &page); err != nil {
		return nil, err
	}
	var found []Source
	for _, r := range page {
		if !WebURL(r.URL) || r.Title == "" {
			continue
		}
		summary := markupText(r.Description)
		if summary == "" {
			summary = markupText(r.Snippet)
		}
		found = append(found, Source{Provider: "wiby", Kind: "web page", Title: markupText(r.Title), URL: r.URL, Summary: excerpt(summary, 240)})
	}
	return clip(found, count), nil
}

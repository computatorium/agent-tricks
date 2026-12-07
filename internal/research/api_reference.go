package research

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// wikiSite is one MediaWiki wiki searched through its public search API.
type wikiSite struct {
	provider, host, kind, credit string
}

const wikiShareAlike = "CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/)"

var (
	wikipediaSite  = wikiSite{"wikipedia", "en.wikipedia.org", "encyclopedia article", "Wikipedia contributors · " + wikiShareAlike}
	wiktionarySite = wikiSite{"wiktionary", "en.wiktionary.org", "dictionary entry", "Wiktionary contributors · " + wikiShareAlike}
	wikibooksSite  = wikiSite{"wikibooks", "en.wikibooks.org", "open textbook", "Wikibooks contributors · " + wikiShareAlike}
	wikinewsSite   = wikiSite{"wikinews", "en.wikinews.org", "news article", "Wikinews contributors · CC BY 2.5 (https://creativecommons.org/licenses/by/2.5/)"}
)

func searchWikipedia(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return searchWiki(ctx, client, wikipediaSite, s, count)
}

func searchWiktionary(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return searchWiki(ctx, client, wiktionarySite, s, count)
}

func searchWikibooks(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return searchWiki(ctx, client, wikibooksSite, s, count)
}

func searchWikinews(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return searchWiki(ctx, client, wikinewsSite, s, count)
}

func searchWiki(ctx context.Context, client *http.Client, site wikiSite, s Search, count int) ([]Source, error) {
	if dated(s) {
		return nil, nil // the search gives a page's last edit, which says nothing of when it was written
	}
	var page struct {
		Query *struct {
			Search []struct{ Title, Snippet string }
		}
	}
	params := url.Values{"action": {"query"}, "list": {"search"}, "srsearch": {s.Query}, "srlimit": {strconv.Itoa(count)},
		"srprop": {"snippet"}, "format": {"json"}, "formatversion": {"2"}}
	if err := indexJSON(ctx, client, "https://"+site.host+"/w/api.php", params, &page); err != nil {
		return nil, err
	}
	if page.Query == nil || page.Query.Search == nil {
		return nil, fmt.Errorf("missing %s results", site.provider)
	}
	var found []Source
	for _, hit := range page.Query.Search {
		if strings.TrimSpace(hit.Title) == "" {
			continue
		}
		article := url.URL{Scheme: "https", Host: site.host, Path: "/wiki/" + strings.ReplaceAll(hit.Title, " ", "_")}
		found = append(found, Source{Provider: site.provider, Kind: site.kind, Title: hit.Title, URL: parenthesesLiteral.Replace(article.String()),
			Summary: spaced(site.credit, excerpt(markupText(hit.Snippet), 300))})
	}
	return clip(found, count), nil
}

func searchWikidata(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	if dated(s) {
		return nil, nil // entities carry no publication date
	}
	var page struct {
		Search []struct{ ID, Label, Description string }
	}
	params := url.Values{"action": {"wbsearchentities"}, "search": {s.Query}, "language": {"en"}, "uselang": {"en"},
		"limit": {strconv.Itoa(count)}, "format": {"json"}}
	if err := indexJSON(ctx, client, "https://www.wikidata.org/w/api.php", params, &page); err != nil {
		return nil, err
	}
	if page.Search == nil {
		return nil, errors.New("missing Wikidata results")
	}
	var found []Source
	for _, hit := range page.Search {
		if hit.ID == "" || hit.Label == "" {
			continue
		}
		found = append(found, Source{Provider: "wikidata", Kind: "entity", Title: hit.Label,
			URL: "https://www.wikidata.org/wiki/" + url.PathEscape(hit.ID), Summary: hit.Description})
	}
	return clip(found, count), nil
}

func searchOpenLibrary(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	query := s.Query
	if dated(s) {
		since, until := bounds(s, "0000-01-01", "9999-12-31")
		query += " first_publish_year:[" + since[:4] + " TO " + until[:4] + "]"
	}
	var page struct {
		Docs []struct {
			Key, Title   string
			FirstPublish int      `json:"first_publish_year"`
			AuthorName   []string `json:"author_name"`
		}
	}
	params := url.Values{"q": {query}, "limit": {strconv.Itoa(count)}, "fields": {"key,title,first_publish_year,author_name"}}
	if err := indexJSON(ctx, client, "https://openlibrary.org/search.json", params, &page); err != nil {
		return nil, err
	}
	if page.Docs == nil {
		return nil, errors.New("missing Open Library results")
	}
	var found []Source
	for _, d := range page.Docs {
		if d.Key == "" || d.Title == "" {
			continue
		}
		var year string
		if d.FirstPublish > 0 {
			year = strconv.Itoa(d.FirstPublish)
		}
		found = append(found, Source{Provider: "openlibrary", Kind: "book", Title: d.Title, URL: "https://openlibrary.org" + d.Key,
			Date: year, Summary: strings.Join(d.AuthorName, ", ")})
	}
	return clip(found, count), nil
}

func searchInternetArchive(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	query := s.Query
	if dated(s) {
		since, until := bounds(s, "0001-01-01", "9999-12-31")
		query = "(" + query + ") AND date:[" + since + " TO " + until + "]"
	}
	var page struct {
		Response *struct {
			Docs []struct{ Identifier, Title, Date string }
		}
	}
	params := url.Values{"q": {query}, "rows": {strconv.Itoa(count)}, "output": {"json"}, "fl[]": {"identifier", "title", "date"}}
	if err := indexJSON(ctx, client, "https://archive.org/advancedsearch.php", params, &page); err != nil {
		return nil, err
	}
	if page.Response == nil || page.Response.Docs == nil {
		return nil, errors.New("missing Internet Archive results")
	}
	var found []Source
	for _, d := range page.Response.Docs {
		if d.Identifier == "" || d.Title == "" {
			continue
		}
		found = append(found, Source{Provider: "archive", Kind: "archived item", Title: d.Title,
			URL: "https://archive.org/details/" + url.PathEscape(d.Identifier), Date: dateOnly(d.Date)})
	}
	return clip(found, count), nil
}

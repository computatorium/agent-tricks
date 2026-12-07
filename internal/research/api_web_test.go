package research

import (
	"net/http"
	"testing"
)

func webCases() []apiCase {
	hn := []Source{
		{Provider: "hackernews", Kind: "discussion thread", Title: "Why asynchronous Rust doesn't work", URL: "https://news.ycombinator.com/item?id=26406989", Date: "2021-03-10", Summary: "603 points, 482 comments · https://theta.eu.org/2021/03/08/async-rust-2.html"},
		{Provider: "hackernews", Kind: "discussion thread", Title: "Futurelock: A subtle risk in async Rust", URL: "https://news.ycombinator.com/item?id=45774086", Date: "2025-10-31", Summary: "449 points, 245 comments · https://rfd.shared.oxide.computer/rfd/0609"},
		{Provider: "hackernews", Kind: "discussion thread", Title: "Async Rust never left the MVP state", URL: "https://news.ycombinator.com/item?id=48019163", Date: "2026-05-05", Summary: "446 points, 266 comments · https://tweedegolf.nl/en/blog/237/async-rust-never-left-the-mvp-state"},
	}
	so := []Source{
		{Provider: "stackoverflow", Kind: "question", Title: "Will this code with unbuffered channel cause goroutine leak in Go?", URL: "https://stackoverflow.com/questions/56349068/will-this-code-with-unbuffered-channel-cause-goroutine-leak-in-go", Date: "2019-05-28", Summary: "score 0 · answered · go, goroutine"},
		{Provider: "stackoverflow", Kind: "question", Title: "goroutine leak with context timeout?", URL: "https://stackoverflow.com/questions/50729437/goroutine-leak-with-context-timeout", Date: "2018-06-06", Summary: "score 0 · unanswered · go, channel, goroutine"},
	}
	mdn := []Source{
		{Provider: "mdn", Kind: "web platform documentation", Title: "Fetch API", URL: "https://developer.mozilla.org/en-US/docs/Web/API/Fetch_API", Summary: "The Fetch API provides an interface for fetching resources (including across the network). It is a more powerful and flexible replacement for XMLHttpRequest."},
		{Provider: "mdn", Kind: "web platform documentation", Title: "Using the Fetch API", URL: "https://developer.mozilla.org/en-US/docs/Web/API/Fetch_API/Using_Fetch", Summary: "The Fetch API provides a JavaScript interface for making HTTP requests and processing the responses."},
	}
	return []apiCase{
		{name: "mdn", search: searchMDN, fixture: "mdn.json", query: Search{Query: "fetch api"}, count: 2,
			host: "developer.mozilla.org", path: "/api/v1/search", params: map[string]string{"q": "fetch api", "size": "2", "locale": "en-US"}, want: mdn},
		{name: "mdn with dates finds nothing", search: searchMDN, query: Search{Query: "fetch", Since: "2020-01-01"}, count: 2, noCall: true},
		{name: "hackernews", search: searchHackerNews, fixture: "hackernews.json", query: Search{Query: "rust async"}, count: 3,
			host: "hn.algolia.com", path: "/api/v1/search", params: map[string]string{"query": "rust async", "tags": "story", "hitsPerPage": "3"}, want: hn},
		{name: "hackernews dated", search: searchHackerNews, fixture: "hackernews.json", query: Search{Query: "rust async", Since: "2020-01-01", Until: "2020-12-31"}, count: 3,
			host: "hn.algolia.com", path: "/api/v1/search", params: map[string]string{"numericFilters": "created_at_i>=1577836800,created_at_i<=1609459199"}, want: hn},
		{name: "stackoverflow", search: searchStackOverflow, fixture: "stackoverflow.json", query: Search{Query: "goroutine leak"}, count: 2,
			host: "api.stackexchange.com", path: "/2.3/search/advanced", params: map[string]string{"q": "goroutine leak", "site": "stackoverflow", "pagesize": "2", "sort": "relevance"}, want: so},
		{name: "stackoverflow dated", search: searchStackOverflow, fixture: "stackoverflow.json", query: Search{Query: "goroutine leak", Since: "2020-01-01", Until: "2020-12-31"}, count: 2,
			host: "api.stackexchange.com", path: "/2.3/search/advanced", params: map[string]string{"fromdate": "1577836800", "todate": "1609459199"}, want: so},
		{name: "wiby", search: searchWiby, fixture: "wiby.json", query: Search{Query: "linux"}, count: 2,
			host: "wiby.me", path: "/json/", params: map[string]string{"q": "linux"}, want: []Source{
				{Provider: "wiby", Kind: "web page", Title: "CELF - Embedded Linux Conference", URL: "https://www.embeddedlinuxconference.com/elc_2009/sponsor.html",
					Summary: "CELF Embedded Linux Conference April 6th-8th, 2009 - San Francisco \"Ubiquity\" Home Registration Location Sessions Program Travel News Sponsors Contact SPONSORS http://ce"},
				{Provider: "wiby", Kind: "web page", Title: "Far assomigliare GNU/Linux a Windows 3.1", URL: "http://choice.tiepi.it/~matteobin/scritti/gnulinux-come-win31.html",
					Summary: "Che sia per nostalgia o per la smania di bizzarrie, ecco come personalizzare GNU"},
			}},
		{name: "wiby with dates finds nothing", search: searchWiby, query: Search{Query: "linux", Until: "2020-01-01"}, count: 2, noCall: true},
	}
}

func TestWebSources(t *testing.T) {
	runAPICases(t, webCases())
}

func TestWebSourceFailures(t *testing.T) {
	runAPIFailures(t, webCases())
}

func TestHackerNewsKeepsThreadWithoutStoryAddress(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return response(r, 200, "application/json", `{"hits":[{"title":"Ask HN: Rust or Go?","url":null,"objectID":"123","created_at":"2024-02-03T04:05:06Z","points":9,"num_comments":4}]}`), nil
	})}
	got, err := searchHackerNews(t.Context(), client, Search{Query: "rust"}, 5)
	if err != nil || len(got) != 1 || got[0].URL != "https://news.ycombinator.com/item?id=123" || got[0].Summary != "9 points, 4 comments" {
		t.Fatal(got, err)
	}
}

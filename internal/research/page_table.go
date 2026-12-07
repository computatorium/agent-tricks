package research

import "time"

// pageIndexes holds search engines read through their results pages. Page rows are searched only as research.scrape allows.
var pageIndexes = []Index{
	{
		Name:         "duckduckgo",
		Description:  "DuckDuckGo web results, read from its HTML results page",
		Availability: Optional,
		Group:        GroupWeb,
		Method:       MethodPage,
		Endpoints:    []Endpoint{{Host: "html.duckduckgo.com", Path: "/html/"}},
		Spacing:      10 * time.Second,
		Automation:   true, // robots.txt allows every path
		NoCache:      true,
		search:       searchDuckDuckGo,
	},
	{
		Name:         "bing",
		Description:  "Bing web results, read from its results page; its robots.txt disallows /search, so only under research.scrape=all",
		Availability: Optional,
		Group:        GroupWeb,
		Method:       MethodPage,
		Endpoints:    []Endpoint{{Host: "www.bing.com", Path: "/search"}},
		Spacing:      10 * time.Second,
		NoCache:      true,
		search:       searchBing,
	},
}

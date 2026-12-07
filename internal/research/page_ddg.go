package research

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DuckDuckGo redirect links carry the destination in the uddg parameter.
var duckDuckGo = pageEngine{
	name:    "duckduckgo",
	request: func(q string) string { return "https://html.duckduckgo.com/html/?" + url.Values{"q": {q}}.Encode() },
	parse:   parseDuckDuckGo,
}

func searchDuckDuckGo(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return duckDuckGo.search(ctx, client, s, count, time.Now)
}

func parseDuckDuckGo(body []byte) ([]pageHit, bool) {
	doc := pageParse(body)
	var hits []pageHit
	for _, result := range pageFind(doc, pageTag("div", "web-result")) {
		if pageHasClass(result, "result--ad") {
			continue
		}
		link := pageFirst(result, pageTag("a", "result__a"))
		if link == nil {
			continue
		}
		target := unwrapDuckDuckGo(pageAttr(link, "href"))
		if target == "" {
			continue
		}
		hits = append(hits, pageHit{Title: pageText(link), URL: target, Snippet: pageText(pageFirst(result, pageTag("a", "result__snippet")))})
	}
	none := pageFirst(doc, pageTag("div", "no-results")) != nil
	return hits, none
}

// unwrapDuckDuckGo returns the address inside a //duckduckgo.com/l/?uddg=
// wrapper without requesting it, or a direct link unchanged.
func unwrapDuckDuckGo(href string) string {
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if u.Hostname() != "duckduckgo.com" {
		return href
	}
	if target := u.Query().Get("uddg"); u.Path == "/l/" && WebURL(target) {
		return target
	}
	return ""
}

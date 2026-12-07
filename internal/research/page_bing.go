package research

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Bing's own rules disallow /search for crawlers, so this engine runs only
// under research.scrape = all.
var bing = pageEngine{
	name:    "bing",
	request: func(q string) string { return "https://www.bing.com/search?" + url.Values{"q": {q}}.Encode() },
	parse:   parseBing,
}

func searchBing(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return bing.search(ctx, client, s, count, time.Now)
}

func parseBing(body []byte) ([]pageHit, bool) {
	doc := pageParse(body)
	var hits []pageHit
	for _, item := range pageFind(doc, func(n *html.Node) bool { return n.Data == "li" && pageHasClass(n, "b_algo") }) {
		heading := pageFirst(item, func(n *html.Node) bool { return n.Data == "h2" })
		if heading == nil {
			continue
		}
		link := pageFirst(heading, func(n *html.Node) bool { return n.Data == "a" })
		if link == nil {
			continue
		}
		hit := pageHit{Title: pageText(link), URL: unwrapBing(pageAttr(link, "href"))}
		if caption := pageFirst(item, pageTag("div", "b_caption")); caption != nil {
			hit.Date, hit.Snippet = bingCaption(caption)
		}
		hits = append(hits, hit)
	}
	none := pageFirst(doc, pageTag("div", "b_no")) != nil || strings.Contains(string(body), "There are no results for")
	return hits, none
}

// bingCaption splits the caption paragraph into its date, when it has one, and its text.
func bingCaption(caption *html.Node) (date, text string) {
	para := pageFirst(caption, func(n *html.Node) bool { return n.Data == "p" })
	if para == nil {
		return "", ""
	}
	text = pageText(para)
	if span := pageFirst(para, pageTag("span", "news_dt")); span != nil {
		raw := pageText(span)
		text = strings.TrimSpace(strings.TrimPrefix(text, raw))
		text = strings.TrimSpace(strings.TrimPrefix(text, "·"))
		if day, err := time.Parse("Jan 2, 2006", raw); err == nil {
			date = day.Format(time.DateOnly)
		}
	}
	return date, text
}

// unwrapBing decodes the target in the u parameter of a bing.com/ck/a link
// (base64 with a two-letter prefix) without requesting the link.
func unwrapBing(href string) string {
	u, err := url.Parse(href)
	if err != nil || u.Hostname() != "www.bing.com" || u.Path != "/ck/a" {
		return href
	}
	encoded := u.Query().Get("u")
	if !strings.HasPrefix(encoded, "a1") {
		return ""
	}
	target, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(encoded[2:], "="))
	if err != nil || !WebURL(string(target)) {
		return ""
	}
	return string(target)
}

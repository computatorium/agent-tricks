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

func searchHackerNews(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"query": {s.Query}, "tags": {"story"}, "hitsPerPage": {strconv.Itoa(count)}}
	if s.Since != "" || s.Until != "" {
		since, until := bounds(s, "1970-01-01", "9999-12-31")
		params.Set("numericFilters", "created_at_i>="+unixBound(since, false)+",created_at_i<="+unixBound(until, true))
	}
	var result struct {
		Hits []struct {
			Title     string
			URL       string
			ObjectID  string `json:"objectID"`
			CreatedAt string `json:"created_at"`
			Points    int
			Comments  int `json:"num_comments"`
		}
	}
	if err := indexJSON(ctx, client, "https://hn.algolia.com/api/v1/search", params, &result); err != nil {
		return nil, err
	}
	if result.Hits == nil {
		return nil, errors.New("missing Hacker News results")
	}
	var found []Source
	for _, h := range result.Hits {
		if h.Title == "" || h.ObjectID == "" {
			continue
		}
		// The thread is the evidence; the story's own address goes in the summary.
		found = append(found, Source{Provider: "hackernews", Kind: "discussion thread", Title: plainMetadata(h.Title),
			URL: "https://news.ycombinator.com/item?id=" + url.QueryEscape(h.ObjectID), Date: dateOnly(h.CreatedAt),
			Summary: spaced(fmt.Sprintf("%d points, %d comments", h.Points, h.Comments), h.URL)})
	}
	return clip(found, count), nil
}

func searchStackOverflow(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"q": {s.Query}, "site": {"stackoverflow"}, "order": {"desc"}, "sort": {"relevance"}, "pagesize": {strconv.Itoa(count)}}
	if s.Since != "" {
		params.Set("fromdate", unixBound(s.Since, false))
	}
	if s.Until != "" {
		params.Set("todate", unixBound(s.Until, true))
	}
	var page struct {
		Items []struct {
			Title, Link string
			Created     int64 `json:"creation_date"`
			Score       int
			Answered    bool `json:"is_answered"`
			Tags        []string
		}
	}
	if err := indexJSON(ctx, client, "https://api.stackexchange.com/2.3/search/advanced", params, &page); err != nil {
		return nil, err
	}
	if page.Items == nil {
		return nil, errors.New("missing Stack Overflow results")
	}
	var found []Source
	for _, q := range page.Items {
		if q.Title == "" || !WebURL(q.Link) {
			continue
		}
		state := "unanswered"
		if q.Answered {
			state = "answered"
		}
		found = append(found, Source{Provider: "stackoverflow", Kind: "question", Title: plainMetadata(q.Title), URL: q.Link,
			Date: unixDate(q.Created), Summary: spaced(fmt.Sprintf("score %d", q.Score), state, joinTags(q.Tags))})
	}
	return clip(found, count), nil
}

func joinTags(tags []string) string { return strings.Join(tags, ", ") }

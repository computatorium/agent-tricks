package research

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	mwmblHost       = "api.mwmbl.org"
	mwmblSearchPath = "/api/v2/search/"
	mwmblMonthlyCap = 1000
	mwmblCredit     = "Search metadata selected from Mwmbl under CC BY-NC-SA 4.0 (https://creativecommons.org/licenses/by-nc-sa/4.0/)."
)

type mwmblSearchKey struct{}

func mwmblSearchRequest(req *http.Request) bool {
	u := req.URL
	return req.Context().Value(mwmblSearchKey{}) == true && req.Method == http.MethodGet &&
		u.Scheme == "https" && u.Host == mwmblHost && u.EscapedPath() == mwmblSearchPath
}

func searchMwmbl(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	// Mwmbl does not expose a publication date for result links.
	if s.Since != "" || s.Until != "" {
		return nil, nil
	}
	var page struct {
		Results []struct{ Title, URL string }
	}
	endpoint := "https://" + mwmblHost + mwmblSearchPath
	ctx = context.WithValue(ctx, mwmblSearchKey{}, true)
	api := http.Client{Transport: client.Transport, Timeout: client.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if err := indexJSON(ctx, &api, endpoint, url.Values{"q": {s.Query}}, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing Mwmbl search results")
	}
	sources := make([]Source, 0, min(count, len(page.Results)))
	for _, result := range page.Results {
		if len(sources) == count {
			break
		}
		if strings.TrimSpace(result.Title) == "" || !WebURL(result.URL) {
			continue
		}
		sources = append(sources, Source{Provider: "mwmbl", Kind: "web result", Title: result.Title, URL: result.URL, Summary: mwmblCredit})
	}
	return sources, nil
}

// The local counter covers this ax cache. The provider controls the total per IP.
type mwmblQuota struct {
	Month    string
	Requests int
}

func (q *mwmblQuota) merge(other mwmblQuota) {
	if other.Month > q.Month || other.Month == q.Month && other.Requests > q.Requests {
		*q = other
	}
}

func (q *mwmblQuota) take(now time.Time) error {
	month := now.UTC().Format("2006-01")
	if q.Month < month {
		*q = mwmblQuota{Month: month}
	}
	if q.Requests >= mwmblMonthlyCap {
		return sourcePause{nextMwmblMonth(now)}
	}
	q.Requests++
	return nil
}

func nextMwmblMonth(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

func mwmblRetryTime(resp *http.Response, now, fallback time.Time) time.Time {
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Reset") != "" {
		return fallback
	}
	prefix, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(prefix), resp.Body), resp.Body}
	message := strings.ToLower(string(prefix))
	if strings.Contains(message, "monthly quota exceeded") || strings.Contains(message, "monthly limit exceeded") {
		return nextMwmblMonth(now)
	}
	return fallback
}

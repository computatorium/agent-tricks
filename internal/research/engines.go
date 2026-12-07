package research

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	tavilyEndpoint = "https://api.tavily.com/search"
	mojeekEndpoint = "https://api.mojeek.com/search"
)

// Only requests constructed by a selected engine adapter can use its API privileges.
type engineRequestKey struct{}

func isEngineRequest(req *http.Request) bool {
	if req.Context().Value(engineRequestKey{}) != true || req.URL.User != nil {
		return false
	}
	endpoint := req.URL.Scheme + "://" + req.URL.Host + req.URL.EscapedPath()
	return endpoint == tavilyEndpoint && req.Method == http.MethodPost ||
		endpoint == mojeekEndpoint && req.Method == http.MethodGet
}

func engineJSON(client *http.Client, req *http.Request, page any) error {
	req = req.WithContext(context.WithValue(req.Context(), engineRequestKey{}, true))
	if !isEngineRequest(req) {
		return errors.New("invalid search API endpoint")
	}
	req.Header.Set("User-Agent", agentToken+"/0.1")
	req.Header.Set("Accept", "application/json")
	api := http.Client{Transport: client.Transport, Timeout: client.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := api.Do(req)
	if err != nil {
		// net/http includes the full request URL in errors. Mojeek authenticates by query parameter.
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		var pause sourcePause
		if errors.As(err, &pause) {
			return pause
		}
		return errors.New("search API request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return errors.New("search API response interrupted")
	}
	if len(data) > limit {
		return errors.New("search API response exceeds 4 MiB")
	}
	if err := json.Unmarshal(data, page); err != nil {
		return errors.New("invalid search API JSON")
	}
	return nil
}

func searchTavily(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	return tavilySearch(ctx, client, s, count, "")
}

func searchTavilyAccount(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	key := strings.TrimSpace(os.Getenv("TAVILY_API_KEY"))
	if key == "" {
		return nil, errors.New("set TAVILY_API_KEY for Tavily account search")
	}
	return tavilySearch(ctx, client, s, count, key)
}

// These APIs accept exclusive boundaries. Find applies the original inclusive window to each result.
func exclusiveDay(day string, offset int, layout string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	bound := t.AddDate(0, 0, offset)
	if bound.Year() < 1 || bound.Year() > 9999 {
		return ""
	}
	return bound.Format(layout)
}

func tavilySearch(ctx context.Context, client *http.Client, s Search, count int, key string) ([]Source, error) {
	count = min(count, 20)
	params := map[string]any{
		"query": s.Query, "max_results": count, "search_depth": "basic",
		"include_published_date": true, "include_answer": false, "include_raw_content": false,
	}
	if start := exclusiveDay(s.Since, -1, time.DateOnly); start != "" {
		params["start_date"] = start
	}
	if end := exclusiveDay(s.Until, 1, time.DateOnly); end != "" {
		params["end_date"] = end
	}
	if s.Since != "" || s.Until != "" {
		params["filter_by_published_date"] = true
	}
	body, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tavilyEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	provider := "tavily"
	if key == "" {
		req.Header.Set("X-Tavily-Access-Mode", "keyless")
	} else {
		provider = "tavily-account"
		req.Header.Set("Authorization", "Bearer "+key)
	}
	var page struct {
		Results []struct {
			Title, URL string
			Published  string `json:"published_date"`
		}
	}
	if err := engineJSON(client, req, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing Tavily search results")
	}
	var sources []Source
	for _, r := range page.Results[:min(count, len(page.Results))] {
		date := dateOnly(r.Published)
		if date == "" {
			if parsed, err := http.ParseTime(r.Published); err == nil {
				date = parsed.UTC().Format(time.DateOnly)
			}
		}
		sources = append(sources, Source{Provider: provider, Kind: "web result", Title: plainMetadata(r.Title), URL: r.URL, Date: date})
	}
	return sources, nil
}

func searchMojeek(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	key := strings.TrimSpace(os.Getenv("MOJEEK_API_KEY"))
	if key == "" {
		return nil, errors.New("set MOJEEK_API_KEY from a plan with storage rights")
	}
	if os.Getenv("AX_MOJEEK_STORAGE_RIGHTS") != "1" {
		return nil, errors.New("set AX_MOJEEK_STORAGE_RIGHTS=1 to confirm that your API plan permits indefinite result storage")
	}
	count = min(count, 40)
	params := url.Values{"q": {s.Query}, "fmt": {"json"}, "t": {strconv.Itoa(count)}, "api_key": {key}}
	if s.Since != "" {
		params.Set("since", strings.ReplaceAll(s.Since, "-", ""))
	}
	if end := exclusiveDay(s.Until, 1, "20060102"); end != "" {
		params.Set("before", end)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mojeekEndpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("could not construct Mojeek request")
	}
	var page struct {
		Response struct {
			Status  string
			Results []struct {
				Title, URL string
				PDate      int64
			}
		}
	}
	if err := engineJSON(client, req, &page); err != nil {
		return nil, err
	}
	if page.Response.Status != "OK" {
		return nil, errors.New("search rejected by Mojeek")
	}
	if page.Response.Results == nil {
		return nil, errors.New("missing Mojeek search results")
	}
	var sources []Source
	for _, r := range page.Response.Results[:min(count, len(page.Response.Results))] {
		var date string
		if r.PDate > 0 {
			date = time.Unix(r.PDate, 0).UTC().Format(time.DateOnly)
		}
		sources = append(sources, Source{Provider: "mojeek", Kind: "web result", Title: plainMetadata(r.Title), URL: r.URL, Date: date})
	}
	return sources, nil
}

package research

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type pageAdapterKey struct{}

const pageBodyLimit = 2 << 20

// pageHit is one result as a results page shows it, before it becomes a Source.
type pageHit struct {
	Title, URL, Snippet, Date string
}

// pageEngine reads one search engine's results page. Each engine supplies how
// to ask and how to read; the shared code does the one request, the refusal
// checks and the pause.
type pageEngine struct {
	name string
	// request builds the address of the results page for a query.
	request func(query string) string
	// parse returns the results on the page and whether it says there are none.
	parse func(body []byte) (hits []pageHit, none bool)
}

// search asks the engine once. It never retries and never follows a redirect;
// a refusal or challenge pauses the engine and is returned as an EnginePause.
func (e pageEngine) search(ctx context.Context, client *http.Client, s Search, count int, now func() time.Time) ([]Source, error) {
	if err := CheckPause(e.name, now()); err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, pageAdapterKey{}, e.name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.request(s.Query), nil)
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", e.name, err)
	}
	req.Header.Set("User-Agent", PageUserAgent)
	req.Header.Set("Accept", "text/html")
	resp, err := pageClient(client).Do(req)
	if err != nil {
		return nil, requestFailure(ctx, e.name, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, pageBodyLimit))
	if err != nil {
		return nil, fmt.Errorf("%s: reading the results page was interrupted", e.name)
	}
	hits, refusal, err := e.judge(resp, body)
	if refusal != "" {
		pause, perr := RecordRefusal(e.name, refusal, now())
		return nil, errors.Join(pause, perr)
	}
	if err != nil {
		return nil, err
	}
	ClearPause(e.name)
	return e.sources(hits, count), nil
}

// pageClient shares the caller's transport, which confines requests to public
// addresses (the pipeline always passes its public client), but refuses redirects and keeps no cookies: a redirect from a
// results page is a consent or challenge wall, not a result.
func pageClient(client *http.Client) *http.Client {
	return &http.Client{Transport: client.Transport, Timeout: client.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func requestFailure(ctx context.Context, name string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var pause sourcePause
	if errors.As(err, &pause) {
		return pause
	}
	return fmt.Errorf("%s: request failed: %w", name, err)
}

// judge sorts a response into results, a refusal that pauses the engine, or an
// ordinary failure. Results are checked first so a result that merely mentions
// a captcha is never mistaken for one.
func (e pageEngine) judge(resp *http.Response, body []byte) (hits []pageHit, refusal string, err error) {
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, "a redirect to " + redirectTarget(resp), nil
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		return nil, fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)), nil
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted:
		return nil, "", fmt.Errorf("%s: HTTP %d %s", e.name, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	hits, none := e.parse(body)
	if len(hits) > 0 {
		return hits, "", nil
	}
	if wall := challengeKind(body); wall != "" {
		return nil, wall, nil
	}
	if resp.StatusCode == http.StatusAccepted {
		return nil, "HTTP 202 without results", nil
	}
	if none {
		return nil, "", nil
	}
	return nil, "an empty page with no results markup", nil
}

func redirectTarget(resp *http.Response) string {
	loc, err := resp.Location()
	if err != nil {
		return "another address"
	}
	return loc.Host + loc.Path
}

// challengeKinds are phrases that identify a wall in a page without results,
// in the order they are tried.
var challengeKinds = []struct {
	kind    string
	phrases []string
}{
	{"a bot check (CAPTCHA)", []string{"captcha", "unusual traffic", "anomaly-modal", "bots use duckduckgo", "anubis", "verify you are human", "verify you're human", "not a robot", "not to be a robot", "firewall"}},
	{"a page that requires JavaScript", []string{"enablejs", "enable javascript", "javascript is required", "requires javascript", "turn on javascript"}},
	{"a consent wall", []string{"before you continue", "consent.", "cookie consent"}},
}

func challengeKind(body []byte) string {
	text := strings.ToLower(string(body))
	for _, kind := range challengeKinds {
		for _, phrase := range kind.phrases {
			if strings.Contains(text, phrase) {
				return kind.kind
			}
		}
	}
	return ""
}

func (e pageEngine) sources(hits []pageHit, count int) []Source {
	seen := map[string]bool{}
	var out []Source
	for _, hit := range hits {
		if len(out) == count {
			break
		}
		if !WebURL(hit.URL) || seen[hit.URL] || strings.TrimSpace(hit.Title) == "" {
			continue
		}
		seen[hit.URL] = true
		out = append(out, Source{Provider: e.name, Kind: "web result", Title: strings.Join(strings.Fields(hit.Title), " "), URL: hit.URL, Date: hit.Date, Summary: excerpt(hit.Snippet, 300)})
	}
	return out
}

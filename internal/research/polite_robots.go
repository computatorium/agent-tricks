package research

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/temoto/robotstxt"
)

func (p *sourceTransport) rules(req *http.Request, origin string) (*robotstxt.Group, bool, error) {
	p.mu.Lock()
	r := p.robots[origin]
	p.mu.Unlock()
	if time.Now().Before(r.until) {
		return r.group, false, nil
	}
	rr, err := http.NewRequestWithContext(req.Context(), http.MethodGet, origin+"/robots.txt", nil)
	if err != nil {
		return nil, false, err
	}
	rr.Header.Set("User-Agent", agentToken+"/0.1")
	if wikipediaHost(req.URL.Hostname()) {
		rr.Header.Set("User-Agent", req.UserAgent())
	}
	rr.Header.Set("Accept", "text/plain")
	key := cacheKey(rr)
	cached := p.cache.read(key)
	looked := false
	data := cached.Body
	until := cached.Until
	if !time.Now().Before(until) {
		looked = true
		var resp *http.Response
		var err error
		if data, resp, err = p.fetchRobots(rr); err != nil {
			return nil, true, err
		}
		reportCacheError(req.Context(), req.URL.Hostname(), p.cache.save(key, resp, data, time.Hour))
		until = p.cache.read(key).Until
	}
	if limitsResearchUse(data) {
		return nil, looked, errors.New("robots.txt Content-Signal restricts using the source in a saved AI research brief")
	}
	parsed, err := robotstxt.FromBytes(data)
	if err != nil {
		return nil, looked, fmt.Errorf("read robots.txt rules: %w", err)
	}
	group := parsed.FindGroup(agentToken)
	if !until.After(time.Now()) { // uncacheable rules are still reused for a while, not refetched per page
		until = time.Now().Add(robotsMemo)
	}
	p.mu.Lock()
	p.robots[origin] = robotsRule{group, until}
	p.mu.Unlock()
	return group, looked, nil
}

// Content Signals supplement path rules with a site's preferences for AI input and retention.
func limitsResearchUse(data []byte) bool {
	applies, hasDirective := false, false
	for raw := range strings.SplitSeq(strings.TrimPrefix(string(data), "\uFEFF"), "\n") {
		line, _, _ := strings.Cut(raw, "#")
		name, value, ok := strings.Cut(strings.ToLower(line), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(name) {
		case "user-agent":
			if hasDirective {
				applies, hasDirective = false, false
			}
			applies = applies || value == "*" || value != "" && strings.HasPrefix(agentToken, value)
		case "content-signal":
			hasDirective = true
			if !applies {
				continue
			}
			for field := range strings.SplitSeq(value, ",") {
				k, v, _ := strings.Cut(field, "=")
				k, v = strings.TrimSpace(k), strings.TrimSpace(v)
				if (k == "ai-input" || k == "search") && v == "no" || k == "use" && v == "immediate" {
					return true
				}
			}
		default:
			hasDirective = true
		}
	}
	return false
}

// fetchRobots downloads one origin's robots.txt. The response's body is
// already read and closed; its headers decide how long the rules may be cached.
func (p *sourceTransport) fetchRobots(rr *http.Request) ([]byte, *http.Response, error) {
	// Follow policy redirects through the same checked transport. No original page is requested until rules are known.
	client := http.Client{Transport: p.base, Timeout: 12 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !WebURL(r.URL.String()) || r.URL.Scheme != rr.URL.Scheme || !strings.EqualFold(r.URL.Host, rr.URL.Host) || loginPage(r.URL.Path) {
			return errors.New("unusable robots.txt redirect")
		}
		return nil
	}}
	resp, err := client.Do(rr)
	if err != nil {
		return nil, nil, fmt.Errorf("could not read robots.txt: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxCacheBody+1))
		if err != nil || len(data) > maxCacheBody {
			return nil, nil, errors.New("could not read bounded robots.txt")
		}
		if bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
			return nil, nil, errors.New("source returned a web page for robots.txt")
		}
		return data, resp, nil
	case http.StatusNotFound, http.StatusGone:
		return nil, resp, nil
	}
	if retry := retryTime(resp.Header, resp.StatusCode, time.Now()); !retry.IsZero() {
		return nil, nil, sourcePause{retry}
	}
	return nil, nil, fmt.Errorf("robots.txt returned HTTP %d; source skipped", resp.StatusCode)
}

package research

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/temoto/robotstxt"
)

const agentToken = "ax-research"

// RespectSources wraps the existing destination and redirect checks with origin pacing and public metadata caching.
func RespectSources(client *http.Client) *http.Client {
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	client.Transport = &sourceTransport{base: next, cache: publicCache(), gap: originDelay, robots: make(map[string]robotsRule)}
	return client
}

type sourceTransport struct {
	base   http.RoundTripper
	cache  sourceCache
	gap    func(string) time.Duration
	mu     sync.Mutex
	robots map[string]robotsRule
}
type robotsRule struct {
	group *robotstxt.Group
	until time.Time
}

// requestKind says which politeness rules a request falls under.
type requestKind struct {
	engine   bool // a selected search API adapter
	mwmbl    bool // the Mwmbl search API, with its monthly quota
	searx    bool // the user's own SearXNG instance, chosen in AX_SEARXNG_URL
	apiIndex bool // a registered API endpoint exempt from robots lookup
	page     bool // a results page of a page row: paced, never cached, no robots lookup
	index    bool // responses are cached
}

func classify(req *http.Request) requestKind {
	k := requestKind{engine: isEngineRequest(req), mwmbl: mwmblSearchRequest(req), searx: searxSearchRequest(req)}
	row, ok := indexFor(req.URL)
	if !ok || req.URL.Scheme != "https" {
		return k
	}
	if row.Method == MethodPage {
		k.page = req.Context().Value(pageAdapterKey{}) == row.Name
		return k
	}
	k.apiIndex = !k.page && !row.Robots
	k.index = !k.page && !row.NoCache
	return k
}

// readsRobots applies robots rules to public pages and API rows that request them.
// A page adapter checks its results path against research.scrape before the request.
func (k requestKind) readsRobots(req *http.Request) bool {
	if k.apiIndex || k.page || k.engine || k.mwmbl || k.searx {
		return false
	}
	return !(req.URL.Hostname() == "api.github.com" && strings.HasPrefix(req.URL.Path, "/repos/"))
}

// admit rejects requests public research must not send and adds the contact
// header Wikipedia asks for.
func admit(req *http.Request, engine bool) (*http.Request, error) {
	if req.URL.User != nil || req.Header.Get("Cookie") != "" || !engine && (req.Method != http.MethodGet || req.Header.Get("Authorization") != "") {
		return nil, errors.New("public research accepts credential-free GET requests")
	}
	if loginPage(req.URL.Path) {
		return nil, errAccessWall
	}
	if wikipediaHost(req.URL.Hostname()) {
		return wikipediaRequest(req)
	}
	return req, nil
}

// call is one request's progress through the transport.
type call struct {
	p       *sourceTransport
	req     *http.Request
	kind    requestKind
	key     string
	cached  cacheEntry
	state   *schedule
	release func()
	held    bool
	delay   time.Duration
}

func (p *sourceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	kind := classify(req)
	req, err := admit(req, kind.engine)
	if err != nil {
		return nil, err
	}
	if kind.page {
		req = pageRequest(req)
	}
	c := &call{p: p, req: req, kind: kind}
	if kind.index {
		c.key = cacheKey(req)
		if resp := c.freshCache(); resp != nil {
			return resp, nil
		}
	}
	origin := req.URL.Scheme + "://" + req.URL.Host
	c.state, c.release, err = p.lockOrigin(req.Context(), origin)
	if err != nil {
		return nil, err
	}
	c.held = true
	defer func() {
		if c.held {
			c.release()
		}
	}()
	if kind.index {
		if resp := c.freshCache(); resp != nil { // another process may have filled it while we waited
			return resp, nil
		}
	}
	if time.Now().Before(c.state.Retry) {
		err := sourcePause{c.state.Retry}
		return c.fallback(err.Error(), err)
	}
	if err := c.pace(origin); err != nil {
		return nil, err
	}
	if err := pauseUntil(req.Context(), c.state.Next); err != nil {
		return c.fallback(err.Error(), err)
	}
	if kind.mwmbl {
		if err := c.state.Mwmbl.take(time.Now()); err != nil {
			return nil, err
		}
	}
	return c.send()
}

func (c *call) freshCache() *http.Response {
	c.cached = c.p.cache.read(c.key)
	if time.Now().Before(c.cached.Until) {
		return c.cached.response(c.req, "cached index")
	}
	return nil
}

// fallback reuses dated metadata that the index allowed us to cache after a temporary failure.
func (c *call) fallback(reason string, err error) (*http.Response, error) {
	if c.req.Context().Err() == nil && c.cached.CanUseStale {
		return c.cached.response(c.req, reason), nil
	}
	return nil, err
}

// pace waits for the origin's turn, and for pages that are crawled rather than
// queried, reads robots.txt first and applies its rules and Crawl-delay.
func (c *call) pace(origin string) error {
	c.delay = c.p.gap(c.req.URL.Hostname())
	if !c.kind.readsRobots(c.req) {
		return nil
	}
	if err := pauseUntil(c.req.Context(), c.state.Next); err != nil {
		return err
	}
	rule, looked, err := c.p.rules(c.req, origin)
	if looked {
		c.state.Next = time.Now().Add(c.delay)
	}
	if err != nil {
		var pause sourcePause
		if errors.As(err, &pause) {
			c.state.Retry = pause.until
		}
		return fmt.Errorf("%w: %w", errAccessWall, err)
	}
	if !rule.Test(c.req.URL.RequestURI()) {
		return fmt.Errorf("%w: robots.txt disallows this path for %s", errAccessWall, agentToken)
	}
	c.delay = max(c.delay, crawlDelay(rule))
	if looked {
		c.state.Next = time.Now().Add(c.delay)
	}
	return nil
}

// crawlDelay is the rule's Crawl-delay, capped so one robots.txt cannot hold an origin back for good.
func crawlDelay(rule *robotstxt.Group) time.Duration {
	return min(rule.CrawlDelay, maxCrawlDelay)
}

func (c *call) send() (*http.Response, error) {
	req := c.req
	resp, err := c.p.base.RoundTrip(req)
	c.state.Next = time.Now().Add(c.delay)
	if err != nil {
		return c.fallback("index unavailable; cached evidence", err)
	}
	c.recordRetry(resp)
	if c.kind.index && (resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 451) {
		c.p.cache.forget(c.key)
	}
	if (resp.StatusCode == 429 || resp.StatusCode >= 500) && c.cached.CanUseStale {
		resp.Body.Close()
		return c.cached.response(req, fmt.Sprintf("index HTTP %d; cached evidence", resp.StatusCode)), nil
	}
	if c.kind.index && resp.StatusCode == http.StatusOK {
		return c.cacheIndex(resp)
	}
	c.held = false
	resp.Body = &heldBody{ReadCloser: resp.Body, release: c.release}
	return resp, nil
}

func (c *call) recordRetry(resp *http.Response) {
	retry := retryTime(resp.Header, resp.StatusCode, time.Now())
	if retry.IsZero() {
		return
	}
	if c.kind.mwmbl {
		retry = mwmblRetryTime(resp, time.Now(), retry)
	}
	if c.req.URL.Hostname() == "www.loc.gov" && resp.StatusCode == http.StatusTooManyRequests && resp.Header.Get("Retry-After") == "" {
		if floor := time.Now().Add(time.Hour); floor.After(retry) {
			retry = floor
		}
	}
	c.state.Retry = retry
}

func (c *call) cacheIndex(resp *http.Response) (*http.Response, error) {
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	resp.Body.Close()
	if err != nil {
		return c.fallback("index transfer interrupted; cached evidence", err)
	}
	if len(data) > limit {
		return nil, errors.New("index response exceeds 4 MiB")
	}
	reportCacheError(c.req.Context(), c.req.URL.Hostname(), c.p.cache.save(c.key, resp, data, 10*time.Minute))
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, nil
}

type heldBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *heldBody) Close() error { err := b.ReadCloser.Close(); b.once.Do(b.release); return err }

// PageUserAgent is the one identity every results-page request carries.
const PageUserAgent = "Mozilla/5.0 (compatible; ax-research/0.1)"

// pageRequest gives a page row's request the fixed identity and no cookies,
// whatever the adapter set, on the transport's private copy.
func pageRequest(req *http.Request) *http.Request {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", PageUserAgent)
	req.Header.Del("Cookie")
	req.Header.Del("Authorization")
	return req
}

package research

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSpecialistIndexesAndDatePrecision(t *testing.T) {
	t.Setenv("AX_SEARXNG_URL", "https://search.example.org")
	pages := map[string]string{
		"api.crossref.org":     `{"message":{"items":[{"title":["A preprint"],"URL":"https://doi.org/10.1/a","published":{"date-parts":[[2025]]},"abstract":"<jats:p>open <b>text</b></jats:p>"}]}}`,
		"api.datacite.org":     `{"data":[{"attributes":{"titles":[{"title":"Open data"}],"url":"https://example.org/data","publicationYear":2025,"types":{"resourceTypeGeneral":"Dataset"}}}]}`,
		"www.ebi.ac.uk":        `{"resultList":{"result":[{"title":"A study","firstPublicationDate":"2025-10-01","fullTextUrlList":{"fullTextUrl":[{"availabilityCode":"S","url":"https://example.org/pay"},{"availabilityCode":"OA","documentStyle":"html","url":"https://example.org/full"}]}}]}}`,
		"datatracker.ietf.org": `{"objects":[{"name":"rfc123","title":"A standard","time":"2025-11-02T00:00:00"}]}`,
		"search.example.org":   `{"results":[{"title":"Official docs","url":"https://example.org/docs","content":"A public original","publishedDate":"2025-03-02"}]}`,
	}
	c := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		body, ok := pages[r.URL.Hostname()]
		if !ok {
			return nil, fmt.Errorf("unexpected host %s", r.URL.Host)
		}
		return response(r, 200, "application/json", body), nil
	})}
	s, err := NewSearch("example", []string{"crossref,datacite,europepmc,ietf,web"}, "2025-01-01", "2025-12-31")
	if err != nil {
		t.Fatal(err)
	}
	_, items, err := Find(t.Context(), c, s, 10)
	if err != nil || len(items) != 5 {
		t.Fatal(items, err)
	}
	for _, v := range items {
		if strings.Contains(v.URL, "/pay") || strings.Contains(v.Summary, "<") {
			t.Fatal(v)
		}
	}
	if inDateRange("2025", "2025-03-01", "2025-12-31") || !inDateRange("2025-03", "2025-03-01", "2025-03-31") {
		t.Fatal("coarse dates mislabeled")
	}
}

func TestRobotsRulesBeforeAnyPublicPageRead(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	var rules, reads int
	parent := transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/robots.txt" {
			rules++
			return response(r, 200, "text/plain", "User-agent: ax-research\nDisallow: /private/\nAllow: /private/public.txt\n"), nil
		}
		reads++
		return response(r, 200, "text/plain", "A readable primary passage."), nil
	})
	c := RespectSources(&http.Client{Transport: parent})
	c.Transport.(*sourceTransport).gap = func(string) time.Duration { return 0 }
	if _, err := Read(t.Context(), c, Source{URL: "https://robots.example.org/private/file"}, ""); err == nil || !strings.Contains(err.Error(), "robots.txt") {
		t.Fatal(err)
	}
	if _, err := Read(t.Context(), c, Source{URL: "https://robots.example.org/private/public.txt"}, ""); err != nil {
		t.Fatal(err)
	}
	if rules != 1 || reads != 1 {
		t.Fatal(rules, reads)
	}
}

func TestCachedFallbackAndRetryAfterPersistAcrossClients(t *testing.T) {
	resetOriginGates(t)
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	var calls atomic.Int32
	parent := transportFunc(func(r *http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return response(r, 200, "application/json", `{"message":{"items":[]}}`), nil
		case 2:
			res := response(r, 429, "text/plain", "rate limited")
			res.Header.Set("Retry-After", "120")
			return res, nil
		default:
			return nil, fmt.Errorf("made a request inside Retry-After")
		}
	})
	newClient := func() *http.Client {
		c := RespectSources(&http.Client{Transport: parent})
		c.Transport.(*sourceTransport).gap = func(string) time.Duration { return 0 }
		return c
	}
	c := newClient()
	ctx, notes := trackCache(context.Background())
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.crossref.org/works?q=cache-fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func(c *http.Client) {
		t.Helper()
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), "items") {
			t.Fatal(string(body), err)
		}
	}
	read(c)
	read(newClient())
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	cache := c.Transport.(*sourceTransport).cache
	key := cacheKey(req)
	entry := cache.read(key)
	entry.Until = time.Now().Add(-time.Minute)
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cache.path(key), data, 0600); err != nil {
		t.Fatal(err)
	}
	read(c)
	read(newClient())
	if calls.Load() != 2 || len(notes.items) < 2 {
		t.Fatal(calls.Load(), notes.items)
	}
	revoked := response(req, 200, "application/json", "")
	revoked.Header.Set("Cache-Control", "no-store")
	cache.save(key, revoked, []byte("private"), time.Minute)
	if cache.read(key).Key != "" {
		t.Fatal("retained revoked cache entry")
	}
}

func TestAutomaticFallbackKeepsExplicitSourceSelection(t *testing.T) {
	t.Setenv("AX_SEARXNG_URL", "")
	var specialist atomic.Int32
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "api.openalex.org" {
			t.Error("automatic search contacted OpenAlex")
		}
		if r.URL.Hostname() == "api.crossref.org" {
			specialist.Add(1)
			return response(r, 200, "application/json", `{"message":{"items":[{"title":["Open methods"],"URL":"https://doi.org/10.1111/example"}]}}`), nil
		}
		return response(r, 503, "text/plain", ""), nil
	})}
	// The fallback stays within the groups selected for this question.
	want := 0
	for _, idx := range Indexes {
		if ChooseMix("open methods").Contains(idx.Group) && idx.inGroup("all") && idx.Runs(ScrapeOpen) {
			want++
		}
	}
	for _, selection := range [][]string{nil, {"github"}} {
		s, err := NewSearch("open methods", selection, "", "")
		if err != nil {
			t.Fatal(err)
		}
		logged, hits, err := Find(t.Context(), client, s, 1)
		if selection == nil {
			if err != nil || len(hits) != 1 || hits[0].Provider != "crossref" || len(logged.Providers) != want || len(logged.Issues) != want-1 {
				t.Fatal(len(logged.Providers), len(logged.Issues), want, logged.Providers, hits, err)
			}
		} else if err == nil || len(hits) != 0 || len(logged.Providers) != 1 {
			t.Fatal(logged, hits, err)
		}
	}
	if specialist.Load() != 1 {
		t.Fatalf("sent %d queries to an additional index", specialist.Load())
	}
}

func TestDeniedSourceStopsAtTheFirstFormat(t *testing.T) {
	for _, test := range []struct {
		robots, body string
		pages        int
	}{
		{"User-agent: *\nContent-Signal: ai-input=no\nAllow: /", "", 0},
		{"User-agent: OtherBot\nUser-agent: ax-research\nContent-Signal: use=immediate", "", 0},
		{"User-agent: *\nContent-Signal: ai-train=no, use=reference\nUser-agent: OtherBot\nContent-Signal: ai-input=no", "<article><p>This is a teaser paragraph before the access notice.</p><p>Subscribe to read this article.</p></article>", 1},
	} {
		t.Run(test.robots, func(t *testing.T) {
			t.Setenv("AX_CACHE_DIR", t.TempDir())
			count := 0
			c := RespectSources(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/robots.txt" {
					return response(r, 200, "text/plain", test.robots), nil
				}
				count++
				return response(r, 200, "text/html", test.body), nil
			})})
			c.Transport.(*sourceTransport).gap = func(string) time.Duration { return 0 }
			_, err := Read(t.Context(), c, Source{URL: "https://arxiv.org/abs/1234.5678"}, "")
			if err == nil || !strings.Contains(err.Error(), "access wall") || count != test.pages {
				t.Fatal(count, err)
			}
		})
	}
}

func TestForbiddenRetryAfterStopsLaterRequests(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	for _, quota := range []string{"", "50"} {
		calls := 0
		base := transportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			res := response(req, http.StatusForbidden, "text/plain", "temporary pause")
			res.Header.Set("Retry-After", "120")
			if quota != "" {
				res.Header.Set("X-RateLimit-Remaining", quota)
			}
			return res, nil
		})
		host, path := "https://api.datacite.org", "/dois"
		if quota != "" {
			host, path = "https://www.ebi.ac.uk", "/europepmc/webservices/rest/search"
		}
		resetOriginGates(t)
		url := host + path
		for i := range 2 {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
			r, err := RespectSources(&http.Client{Transport: base}).Do(req)
			if r != nil {
				r.Body.Close()
			}
			if i == 0 && (err != nil || r.StatusCode != 403) || i == 1 && (err == nil || !strings.Contains(err.Error(), "pause")) {
				t.Fatalf("quota %q request %d: %v, %v", quota, i, r, err)
			}
		}
		if calls != 1 {
			t.Fatalf("quota %q made %d requests", quota, calls)
		}
	}
	now := time.Unix(1800000000, 0)
	h := http.Header{"X-Ratelimit-Reset": {"5400"}, "X-Ratelimit-Remaining": {"0"}}
	if got := retryTime(h, http.StatusOK, now); !got.Equal(now.Add(90 * time.Minute)) {
		t.Fatalf("lost reset duration: %s", got)
	}
}

// An absurd Retry-After must not block an origin for decades.
func TestRetryAfterIsCapped(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, raw := range []string{"4294967295", now.Add(40 * 365 * 24 * time.Hour).UTC().Format(http.TimeFormat)} {
		got := retryTime(http.Header{"Retry-After": {raw}}, http.StatusTooManyRequests, now)
		if want := now.Add(maxRetryWait); !got.Equal(want) {
			t.Errorf("Retry-After %q gave %s, want %s", raw, got, want)
		}
	}
	short := retryTime(http.Header{"Retry-After": {"30"}}, http.StatusTooManyRequests, now)
	if !short.Equal(now.Add(30 * time.Second)) {
		t.Errorf("short wait changed: %s", short)
	}
}

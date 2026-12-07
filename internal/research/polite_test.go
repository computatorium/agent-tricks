package research

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/filelock"
	"github.com/temoto/robotstxt"
)

func quickClient(t *testing.T, parent http.RoundTripper) *http.Client {
	t.Helper()
	resetOriginGates(t)
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	c := RespectSources(&http.Client{Transport: parent})
	c.Transport.(*sourceTransport).gap = func(string) time.Duration { return 0 }
	return c
}

// A Crawl-delay of days must not hold an origin back for longer than the cap.
func TestCrawlDelayIsCapped(t *testing.T) {
	group, err := robotstxt.FromString("User-agent: *\nCrawl-delay: 99999\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := crawlDelay(group.FindGroup(agentToken)); got != maxCrawlDelay {
		t.Fatalf("crawlDelay = %v, want the %v cap", got, maxCrawlDelay)
	}
	c := quickClient(t, transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/robots.txt" {
			return response(r, 200, "text/plain", "User-agent: *\nCrawl-delay: 99999\n"), nil
		}
		return response(r, 200, "text/plain", "A readable primary passage."), nil
	}))
	// The delay is paid before the first page; a short deadline reports the pause instead of waiting it out.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err = Read(ctx, c, Source{URL: "https://slow.example.org/page"}, "")
	var pause sourcePause
	if !errors.As(err, &pause) {
		t.Fatalf("Read = %v, want a pause for the crawl delay", err)
	}
	gate, ok := originGates.Load("https://slow.example.org")
	if !ok {
		t.Fatal("no gate for the origin")
	}
	wait := time.Until(gate.(*originGate).schedule.Next)
	if wait > maxCrawlDelay+time.Second || wait < maxCrawlDelay/2 {
		t.Fatalf("origin next allowed in %v, want about %v", wait, maxCrawlDelay)
	}
}

// A lock that cannot be taken is an error, not a silent loss of cross-process pacing.
func TestOriginLockFailureIsReported(t *testing.T) {
	if f, err := filelock.Acquire(filepath.Join(t.TempDir(), "probe.lock")); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("file locking unavailable on this platform")
	} else if f != nil {
		f.Close()
	}
	var sent int
	c := quickClient(t, transportFunc(func(r *http.Request) (*http.Response, error) {
		sent++
		return response(r, 200, "application/json", "{}"), nil
	}))
	transport := c.Transport.(*sourceTransport)
	origin := "https://lock.example.org"
	// A directory where the lock file belongs makes opening it fail.
	if err := os.Mkdir(lockPath(transport, origin), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := c.Get("https://lock.example.org/page")
	if err == nil || !strings.Contains(err.Error(), "cross-process pacing") {
		t.Fatalf("lock failure = %v, want it reported", err)
	}
	if sent != 0 {
		t.Fatalf("sent %d requests without the origin lock", sent)
	}
	if _, held := originGates.Load(origin); held {
		g, _ := originGates.Load(origin)
		select {
		case g.(*originGate).token <- struct{}{}:
			<-g.(*originGate).token
		default:
			t.Fatal("origin gate left held after the failed lock")
		}
	}
}

func lockPath(p *sourceTransport, origin string) string {
	return filepath.Join(p.cache.Dir, "origin-"+originKey(origin)+".lock")
}

// Write failures reach the caller.
func TestCacheWriteErrorsAreReported(t *testing.T) {
	missing := sourceCache{Dir: filepath.Join(t.TempDir(), "gone")}
	resp := response(&http.Request{}, 200, "application/json", "{}")
	if err := missing.save("ab"+strings.Repeat("0", 62), resp, []byte("{}"), time.Minute); err == nil {
		t.Fatal("save into a missing directory reported no error")
	}
	if err := atomicCacheFile(missing.Dir, filepath.Join(missing.Dir, "x"), nil); err == nil {
		t.Fatal("atomicCacheFile into a missing directory reported no error")
	}

	c := quickClient(t, transportFunc(func(r *http.Request) (*http.Response, error) {
		return response(r, 200, "application/json", `{"message":{"items":[]}}`), nil
	}))
	transport := c.Transport.(*sourceTransport)
	ctx, notes := trackCache(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.crossref.org/works?q=unwritable", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A directory in the slot's place makes the final rename fail.
	if err := os.Mkdir(transport.cache.path(cacheKey(req)), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if notes.fromCache || len(notes.items) == 0 || !strings.Contains(strings.Join(notes.items, "\n"), "not cached") {
		t.Fatalf("cache write failure not reported: %v", notes.items)
	}
}

// Callers that pass no client share one.
func TestSharedClientIsReused(t *testing.T) {
	first, second := sharedClient(), sharedClient()
	if first != second || first.Transport != second.Transport {
		t.Fatal("sharedClient built a second client")
	}
}

// A SearXNG instance's robots.txt usually disallows /search for crawlers.
// The user chose the instance as a JSON API, so the search must still run.
func TestWebSearchIgnoresRobotsDisallowOfSearch(t *testing.T) {
	t.Setenv("AX_SEARXNG_URL", "https://searx.example.org")
	var searched bool
	c := quickClient(t, transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/robots.txt":
			return response(r, 200, "text/plain", "User-agent: *\nDisallow: /search\n"), nil
		case "/search":
			searched = true
			return response(r, 200, "application/json", `{"results":[{"title":"Docs","url":"https://example.org/docs"}]}`), nil
		}
		return response(r, 404, "text/plain", ""), nil
	}))
	found, err := searchWeb(t.Context(), c, Search{Query: "go"}, 5)
	if err != nil || !searched || len(found) != 1 {
		t.Fatalf("searchWeb = %v, %v (searched %v)", found, err, searched)
	}
	// A crawled page on the same origin still obeys robots.txt.
	if _, err := Read(t.Context(), c, Source{URL: "https://searx.example.org/search?q=x"}, ""); err == nil || !strings.Contains(err.Error(), "robots.txt") {
		t.Fatalf("page read of a disallowed path = %v, want a robots.txt refusal", err)
	}
}

// fakePDFToText puts a pdftotext double first on PATH. Like Xpdf's, it cannot
// read standard input: it fails when its input argument is "-". Otherwise it
// prints the file, so tests never run a real pdftotext.
func fakePDFToText(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script double")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nin=\"$3\"\nif [ \"$in\" = - ]; then echo 'cannot read PDF from stdin' >&2; exit 1; fi\ncat \"$in\"\n"
	if err := os.WriteFile(filepath.Join(dir, "pdftotext"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The PDF must reach pdftotext as a file.
func TestPDFReachesPdftotextAsFile(t *testing.T) {
	fakePDFToText(t)
	p, err := readPDF(t.Context(), "https://example.org/a.pdf", []byte("%PDF-1.4 the phrase to find"), "phrase to find")
	if err != nil || !strings.Contains(p.Text, "phrase to find") || p.Location != "PDF page 1" {
		t.Fatalf("readPDF = %#v, %v", p, err)
	}
}

func TestPageRowsGetFixedIdentityAndNoCache(t *testing.T) {
	saved := pageIndexes
	t.Cleanup(func() { pageIndexes = saved; Indexes = slices.Concat(coreIndexes, apiIndexes, pageIndexes) })
	pageIndexes = []Index{{Name: "eng", Group: GroupWeb, Method: MethodPage, Endpoints: []Endpoint{{"search.example.com", "/search"}}, Spacing: 6 * time.Second}}
	Indexes = slices.Concat(coreIndexes, apiIndexes, pageIndexes)
	req, _ := http.NewRequest(http.MethodGet, "https://search.example.com/search?q=x", nil)
	req.Header.Set("User-Agent", "other")
	req.Header.Set("Cookie", "a=b")
	if k := classify(req); !k.readsRobots(req) {
		t.Fatal("ordinary page readers must check robots rules")
	}
	req = req.WithContext(context.WithValue(req.Context(), pageAdapterKey{}, "eng"))
	k := classify(req)
	if !k.page || k.index || k.apiIndex || k.readsRobots(req) {
		t.Fatalf("%+v", k)
	}
	got := pageRequest(req)
	if got.Header.Get("User-Agent") != PageUserAgent || got.Header.Get("Cookie") != "" {
		t.Fatal(got.Header)
	}
	if originDelay("search.example.com") != 6*time.Second || originDelay("unknown.example") != 300*time.Millisecond {
		t.Fatal("spacing is not taken from the table")
	}
}

func TestReaderRedirectToSearchPageChecksRobots(t *testing.T) {
	client := quickClient(t, transportFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/robots.txt":
			return response(req, 200, "text/plain", "User-agent: *\nDisallow: /search\n"), nil
		case req.URL.Hostname() == "example.org":
			resp := response(req, 302, "text/plain", "")
			resp.Header.Set("Location", "https://www.bing.com/search?q=test")
			return resp, nil
		default:
			t.Fatalf("reader requested forbidden page %s", req.URL)
			return nil, nil
		}
	}))
	_, err := client.Get("https://example.org/citation")
	if !errors.Is(err, errAccessWall) {
		t.Fatal(err)
	}
}

func TestFindReportsLiveMethodWhenCacheWriteFails(t *testing.T) {
	var cache sourceCache
	client := quickClient(t, transportFunc(func(req *http.Request) (*http.Response, error) {
		if err := os.Mkdir(cache.path(cacheKey(req)), 0700); err != nil {
			return nil, err
		}
		return response(req, 200, "application/json", `{"message":{"items":[{"title":["Open methods"],"URL":"https://example.org/methods"}]}}`), nil
	}))
	cache = client.Transport.(*sourceTransport).cache
	s, err := NewSearch("open methods", []string{"crossref"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	logged, hits, err := Find(t.Context(), client, s, 1)
	if err != nil || len(hits) != 1 || hits[0].Method != "api" || !strings.Contains(strings.Join(logged.Cache, " "), "not cached") {
		t.Fatalf("%+v %v %v", hits, logged.Cache, err)
	}
}

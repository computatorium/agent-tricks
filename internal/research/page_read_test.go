package research

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type pageTransport struct {
	status   int
	header   http.Header
	body     string
	requests []*http.Request
}

func (p *pageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p.requests = append(p.requests, req)
	header := p.header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: p.status, Header: header, Body: io.NopCloser(strings.NewReader(p.body)), Request: req}, nil
}

func pageFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "page", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func pageClock(t *testing.T) *time.Time {
	t.Helper()
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	return &now
}

func runPage(e pageEngine, tr *pageTransport, now *time.Time) ([]Source, error) {
	return e.search(context.Background(), &http.Client{Transport: tr}, Search{Query: "go concurrency patterns"}, 10, func() time.Time { return *now })
}

func TestPageEnginesParseResults(t *testing.T) {
	cases := []struct {
		engine pageEngine
		file   string
		urls   []string
		date   string
	}{
		{duckDuckGo, "ddg_results.html", []string{"https://go.dev/blog/pipelines", "https://github.com/lotusirous/go-concurrency-patterns", "https://golangtutorial.com/golang-concurrency-patterns/"}, ""},
		{bing, "bing_results.html", []string{"https://go.dev/blog/pipelines", "", ""}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.engine.name, func(t *testing.T) {
			hits, none := tc.engine.parse([]byte(pageFixture(t, tc.file)))
			if none || len(hits) != 3 {
				t.Fatalf("hits = %d none = %v, want 3 results", len(hits), none)
			}
			for i, want := range tc.urls {
				if want != "" && hits[i].URL != want {
					t.Errorf("hit %d url = %q, want %q", i, hits[i].URL, want)
				}
				if hits[i].Title == "" || !WebURL(hits[i].URL) {
					t.Errorf("hit %d = %+v, want a title and a web address", i, hits[i])
				}
			}
			if hits[0].Snippet == "" {
				t.Error("first hit has no snippet")
			}
		})
	}
}

func TestBingSkipsIncompleteResults(t *testing.T) {
	body := `<li class="b_algo">missing heading</li><li class="b_algo"><h2>missing link</h2></li>
		<li class="b_algo"><h2><a href="https://example.org">Complete</a></h2></li>`
	hits, none := parseBing([]byte(body))
	if none || len(hits) != 1 || hits[0].Title != "Complete" {
		t.Fatalf("parseBing returned %v, none=%v", hits, none)
	}
}

func TestBingReadsDateAndSnippet(t *testing.T) {
	hits, _ := bing.parse([]byte(pageFixture(t, "bing_results.html")))
	if hits[0].Date != "2014-03-13" || !strings.HasPrefix(hits[0].Snippet, "Go Concurrency Patterns (video)") {
		t.Errorf("first hit = %+v, want date 2014-03-13 and the caption without it", hits[0])
	}
}

func TestPageSearchSendsOneFixedRequest(t *testing.T) {
	now := pageClock(t)
	tr := &pageTransport{status: 200, body: pageFixture(t, "ddg_results.html")}
	sources, err := runPage(duckDuckGo, tr, now)
	if err != nil || len(sources) != 3 {
		t.Fatalf("sources = %d err = %v, want 3 results", len(sources), err)
	}
	if len(tr.requests) != 1 {
		t.Fatalf("requests = %d, want exactly one", len(tr.requests))
	}
	req := tr.requests[0]
	if got := req.Header.Get("User-Agent"); got != PageUserAgent {
		t.Errorf("User-Agent = %q", got)
	}
	if req.Method != http.MethodGet || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" || req.URL.Query().Get("q") != "go concurrency patterns" {
		t.Errorf("request = %s %s with headers %v", req.Method, req.URL, req.Header)
	}
	if sources[0].Provider != "duckduckgo" || sources[0].Kind != "web result" {
		t.Errorf("source = %+v", sources[0])
	}
}

func TestPageRefusalsAndChallenges(t *testing.T) {
	cases := []struct {
		name   string
		engine pageEngine
		status int
		header http.Header
		body   string
		want   string
	}{
		{"duckduckgo anomaly form", duckDuckGo, 202, nil, "@ddg_challenge.html", "bot check"},
		{"duckduckgo 403", duckDuckGo, 403, nil, "forbidden", "HTTP 403"},
		{"429", duckDuckGo, 429, nil, "slow down", "HTTP 429"},
		{"503", bing, 503, nil, "", "HTTP 503"},
		{"redirect to a captcha", bing, 302, http.Header{"Location": {"https://yandex.com/showcaptcha?cc=1"}}, "", "redirect to yandex.com/showcaptcha"},
		{"javascript required", bing, 200, nil, "@google_enablejs.html", "JavaScript"},
		{"anubis proof of work", bing, 200, nil, "@startpage_anubis.html", "bot check"},
		{"captcha page", bing, 200, nil, "@mojeek_captcha.html", "bot check"},
		{"firewall", duckDuckGo, 200, nil, "@ecosia_firewall.html", "bot check"},
		{"consent wall", bing, 200, nil, "<html><body>Before you continue to the search, accept cookies</body></html>", "consent"},
		{"empty shell", duckDuckGo, 200, nil, "<html><body><div id=app></div></body></html>", "empty page"},
		{"202 with nothing", bing, 202, nil, "<html></html>", "HTTP 202"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := pageClock(t)
			body := tc.body
			if strings.HasPrefix(body, "@") {
				body = pageFixture(t, body[1:])
			}
			tr := &pageTransport{status: tc.status, header: tc.header, body: body}
			sources, err := runPage(tc.engine, tr, now)
			var pause EnginePause
			if !errors.As(err, &pause) || !strings.Contains(pause.Reason, tc.want) || len(sources) != 0 {
				t.Fatalf("err = %v sources = %d, want a pause because of %q", err, len(sources), tc.want)
			}
			if !pause.Until.Equal(now.Add(time.Hour)) {
				t.Errorf("paused until %v, want one hour", pause.Until)
			}
			if len(tr.requests) != 1 {
				t.Errorf("requests = %d, want no retry and no redirect followed", len(tr.requests))
			}
		})
	}
}

func TestPageNoResultsIsNotAChallenge(t *testing.T) {
	now := pageClock(t)
	tr := &pageTransport{status: 200, body: `<html><body><div class="no-results">No results.</div></body></html>`}
	sources, err := runPage(duckDuckGo, tr, now)
	if err != nil || len(sources) != 0 {
		t.Fatalf("sources = %d err = %v, want an empty answer without error", len(sources), err)
	}
	if err := CheckPause("duckduckgo", *now); err != nil {
		t.Errorf("an empty answer paused the engine: %v", err)
	}
}

func TestPageResultMentioningCaptchaIsAResult(t *testing.T) {
	now := pageClock(t)
	body := `<div class="result results_links web-result"><a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.org%2Fcaptcha">How a CAPTCHA works</a></div>`
	sources, err := runPage(duckDuckGo, &pageTransport{status: 200, body: body}, now)
	if err != nil || len(sources) != 1 || sources[0].URL != "https://example.org/captcha" {
		t.Fatalf("sources = %+v err = %v", sources, err)
	}
}

func TestPausedEngineSendsNothingThenDoublesOnNextRefusal(t *testing.T) {
	now := pageClock(t)
	blocked := &pageTransport{status: 403}
	if _, err := runPage(duckDuckGo, blocked, now); err == nil {
		t.Fatal("first refusal returned no error")
	}
	*now = now.Add(30 * time.Minute)
	again := &pageTransport{status: 200, body: pageFixture(t, "ddg_results.html")}
	if _, err := runPage(duckDuckGo, again, now); !errors.As(err, new(EnginePause)) || len(again.requests) != 0 {
		t.Fatalf("err = %v requests = %d, want a pause and no request", err, len(again.requests))
	}
	*now = now.Add(31 * time.Minute)
	if _, err := runPage(duckDuckGo, blocked, now); err == nil {
		t.Fatal("second refusal returned no error")
	}
	var pause EnginePause
	_, err := runPage(duckDuckGo, again, now)
	if !errors.As(err, &pause) || !pause.Until.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("err = %v, want a two hour pause after a second refusal", err)
	}
	*now = now.Add(3 * time.Hour)
	if sources, err := runPage(duckDuckGo, again, now); err != nil || len(sources) != 3 {
		t.Fatalf("after the pause: sources = %d err = %v", len(sources), err)
	}
}

func TestPauseOfOneEngineLeavesOthers(t *testing.T) {
	now := pageClock(t)
	if _, err := runPage(duckDuckGo, &pageTransport{status: 429}, now); err == nil {
		t.Fatal("no refusal")
	}
	ok := &pageTransport{status: 200, body: pageFixture(t, "bing_results.html")}
	if sources, err := runPage(bing, ok, now); err != nil || len(sources) != 3 {
		t.Fatalf("bing: sources = %d err = %v", len(sources), err)
	}
}

func TestPageOtherStatusIsAnErrorWithoutPause(t *testing.T) {
	now := pageClock(t)
	if _, err := runPage(duckDuckGo, &pageTransport{status: 500}, now); err == nil || errors.As(err, new(EnginePause)) {
		t.Fatalf("err = %v, want a plain HTTP 500 error", err)
	}
	if err := CheckPause("duckduckgo", *now); err != nil {
		t.Errorf("HTTP 500 paused the engine: %v", err)
	}
}

func TestPageSearchCapsAndDeduplicates(t *testing.T) {
	now := pageClock(t)
	item := `<div class="result web-result"><a class="result__a" href="https://example.org/a">A</a></div>`
	tr := &pageTransport{status: 200, body: item + item + strings.ReplaceAll(item, "/a", "/b") + strings.ReplaceAll(item, "/a", "/c")}
	sources, err := duckDuckGo.search(context.Background(), &http.Client{Transport: tr}, Search{Query: "x"}, 2, func() time.Time { return *now })
	if err != nil || len(sources) != 2 || sources[1].URL != "https://example.org/b" {
		t.Fatalf("sources = %+v err = %v", sources, err)
	}
}

func TestUnwrapLinks(t *testing.T) {
	cases := []struct{ name, got, want string }{
		{"ddg wrapper", unwrapDuckDuckGo("//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fa%3Fb%3D1&rut=x"), "https://go.dev/a?b=1"},
		{"ddg ad", unwrapDuckDuckGo("https://duckduckgo.com/y.js?ad_domain=x"), ""},
		{"ddg wrapper with a non-web target", unwrapDuckDuckGo("//duckduckgo.com/l/?uddg=javascript%3Aalert(1)"), ""},
		{"ddg direct", unwrapDuckDuckGo("https://example.org/x"), "https://example.org/x"},
		{"bing wrapper", unwrapBing("https://www.bing.com/ck/a?!&&p=x&u=a1aHR0cHM6Ly9nby5kZXYvYmxvZy9waXBlbGluZXM&ntb=1"), "https://go.dev/blog/pipelines"},
		{"bing bad prefix", unwrapBing("https://www.bing.com/ck/a?u=zzaHR0cHM6Ly9nby5kZXY"), ""},
		{"bing bad base64", unwrapBing("https://www.bing.com/ck/a?u=a1!!!"), ""},
		{"bing direct", unwrapBing("https://example.org/x"), "https://example.org/x"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestPageRowsThroughThePoliteTransport(t *testing.T) {
	resetOriginGates(t)
	pageClock(t)
	for _, name := range []string{"duckduckgo", "bing"} {
		fake := &pageTransport{status: 200, body: pageFixture(t, map[string]string{"duckduckgo": "ddg_results.html", "bing": "bing_results.html"}[name])}
		client := RespectSources(&http.Client{Transport: fake})
		var row Index
		for _, idx := range Indexes {
			if idx.Name == name {
				row = idx
			}
		}
		if row.Method != MethodPage || row.Spacing < 5*time.Second {
			t.Fatalf("%s row = %+v, want a page row spaced by seconds", name, row)
		}
		sources, err := row.search(context.Background(), client, Search{Query: "go"}, 5)
		if err != nil || len(sources) != 3 {
			t.Fatalf("%s: sources = %d err = %v", name, len(sources), err)
		}
		if len(fake.requests) != 1 || fake.requests[0].Header.Get("User-Agent") != PageUserAgent {
			t.Errorf("%s: requests = %d, want one carrying the fixed User-Agent", name, len(fake.requests))
		}
		for _, req := range fake.requests {
			if strings.Contains(req.URL.Path, "robots") {
				t.Errorf("%s: robots.txt requested", name)
			}
		}
	}
}

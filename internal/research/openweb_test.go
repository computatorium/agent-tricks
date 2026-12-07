package research

import (
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestMwmblSearchRetainsOnlyDiscoveryMetadata(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if !mwmblSearchRequest(r) || r.Method != http.MethodGet || r.URL.RawQuery != "q=A%2BB+%26+C" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		return response(r, http.StatusOK, "application/json", `{"results":[
			{"title":"Invalid result","url":"javascript:void(0)"},
			{"title":"A < B","url":"https://example.org/start","content":"third-party text"},
			{"title":"Another page","url":"https://example.org/another"}
		],"images":[{"title":"Ignored image"}]}`), nil
	})}
	s := Search{Query: "A+B & C"}
	results, err := searchMwmbl(t.Context(), client, s, 1)
	if err != nil || len(results) != 1 {
		t.Fatal(results, err)
	}
	want := Source{Provider: "mwmbl", Kind: "web result", Title: "A < B", URL: "https://example.org/start", Summary: mwmblCredit}
	if results[0] != want {
		t.Fatalf("got %+v, want %+v", results[0], want)
	}
	s.Since = "2026-01-01"
	if results, err = searchMwmbl(t.Context(), client, s, 1); err != nil || len(results) != 0 || calls != 1 {
		t.Fatal(results, err, calls)
	}
}

func TestMwmblQuotaAcrossProcesses(t *testing.T) {
	const origin = "https://" + mwmblHost
	const child = "AX_TEST_MWMBL_QUOTA_CHILD"
	secondProcess := os.Getenv(child) == "1"
	if !secondProcess {
		t.Setenv("AX_CACHE_DIR", t.TempDir())
		resetOriginGates(t)
	}
	s := Search{Query: "compilers"}
	calls := 0
	client := RespectSources(&http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if secondProcess || !mwmblSearchRequest(req) {
			t.Fatalf("unexpected upstream request %s", req.URL)
		}
		return response(req, http.StatusOK, "application/json", `{"results":[{"title":"Compiler", "url":"https://example.org/"}]}`), nil
	})})
	transport := client.Transport.(*sourceTransport)
	if !secondProcess {
		state, release, err := transport.lockOrigin(t.Context(), origin)
		if err != nil {
			t.Fatal(err)
		}
		state.Mwmbl = mwmblQuota{Month: time.Now().UTC().Format("2006-01"), Requests: 999}
		release()
	}
	items, err := searchMwmbl(t.Context(), client, s, 1)
	if secondProcess {
		var pause sourcePause
		if !errors.As(err, &pause) || calls != 0 || len(items) != 0 {
			t.Fatal(items, err, calls)
		}
		return
	}
	if err != nil || calls != 1 || len(items) != 1 {
		t.Fatal(items, err, calls)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, origin+mwmblSearchPath+"?q=compilers", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ax-research/0.1")
	if mwmblSearchRequest(req) {
		t.Fatal("ordinary reader request received Mwmbl search privileges")
	}
	if transport.cache.read(cacheKey(req)).Key != "" {
		t.Fatal("raw Mwmbl response was cached")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMwmblQuotaAcrossProcesses$")
	cmd.Env = append(os.Environ(), child+"=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("second process: %v\n%s", err, output)
	}
}

func TestMwmblMonthlyQuotaAndBackoff(t *testing.T) {
	now := time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC)
	reset := now.Add(time.Second)
	q := mwmblQuota{Month: "2026-12", Requests: 998}
	q.merge(mwmblQuota{Month: "2026-12", Requests: 999})
	q.merge(mwmblQuota{Month: "2026-11", Requests: 1000})
	if err := q.take(now); err != nil {
		t.Fatal(err)
	}
	if err := q.take(now); err != (sourcePause{reset}) {
		t.Fatalf("got %v, want pause until %s", err, reset)
	}
	if err := q.take(reset); err != nil || q.Requests != 1 {
		t.Fatal(q, err)
	}
	for _, test := range []struct {
		message, retryAfter string
		want                time.Time
	}{
		{`{"detail":"Monthly quota exceeded"}`, "", reset},
		{`{"detail":"Rate limit exceeded"}`, "", now.Add(time.Minute)},
		{`{"detail":"Monthly quota exceeded"}`, "60", now.Add(time.Minute)},
	} {
		r := &http.Response{StatusCode: http.StatusTooManyRequests, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(test.message))}
		if test.retryAfter != "" {
			r.Header.Set("Retry-After", test.retryAfter)
		}
		if got := mwmblRetryTime(r, now, now.Add(time.Minute)); !got.Equal(test.want) {
			t.Errorf("%s: got %s, want %s", test.message, got, test.want)
		}
		body, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil || string(body) != test.message {
			t.Fatal(string(body), err)
		}
	}
}

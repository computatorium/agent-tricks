package research

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEngineDiscoveryMetadata(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	t.Setenv("TAVILY_API_KEY", "example-token")
	t.Setenv("MOJEEK_API_KEY", "example-token")
	t.Setenv("AX_MOJEEK_STORAGE_RIGHTS", "1")
	search := Search{Query: "parser & compiler", Since: "2025-01-01", Until: "2025-01-31"}
	calls := 0
	transport := transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		switch req.URL.Host {
		case "api.tavily.com":
			if req.Method != http.MethodPost || req.URL.Path != "/search" || req.URL.RawQuery != "" {
				t.Fatal("incorrect Tavily request")
			}
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["query"] != search.Query || body["search_depth"] != "basic" || body["max_results"] != float64(20) ||
				body["start_date"] != "2024-12-31" || body["end_date"] != "2025-02-01" || body["filter_by_published_date"] != true ||
				body["include_published_date"] != true || body["include_raw_content"] != false || body["include_answer"] != false {
				t.Fatal("incorrect Tavily search options")
			}
			if calls == 1 && (req.Header.Get("X-Tavily-Access-Mode") != "keyless" || req.Header.Get("Authorization") != "") ||
				calls == 2 && (req.Header.Get("Authorization") != "Bearer example-token" || req.Header.Get("X-Tavily-Access-Mode") != "") {
				t.Fatal("incorrect Tavily access mode")
			}
			return response(req, 200, "application/json", `{"results":[{"title":"Compiler &amp; tools","url":"https://example.com","published_date":"Thu, 02 Jan 2025 00:00:00 GMT","content":"indexed snippet","raw_content":"full page"}],"answer":"generated answer"}`), nil
		case "api.mojeek.com":
			q := req.URL.Query()
			if req.Method != http.MethodGet || req.URL.Path != "/search" || q.Get("q") != search.Query || q.Get("api_key") != "example-token" ||
				q.Get("since") != "20250101" || q.Get("before") != "20250201" || q.Get("fmt") != "json" || q.Get("t") != "40" {
				t.Fatal("incorrect Mojeek request")
			}
			return response(req, 200, "application/json", `{"response":{"status":"OK","results":[{"title":"Compiler &amp; tools","url":"https://example.com","pdate":1735776000,"desc":"indexed snippet"}]}}`), nil
		}
		return nil, errors.New("unexpected destination")
	})
	client := RespectSources(&http.Client{Transport: transport})
	client.Transport.(*sourceTransport).gap = func(string) time.Duration { return 0 }
	for _, engine := range []struct {
		name   string
		search func(context.Context, *http.Client, Search, int) ([]Source, error)
	}{{"tavily", searchTavily}, {"tavily-account", searchTavilyAccount}, {"mojeek", searchMojeek}} {
		sources, err := engine.search(t.Context(), client, search, 100)
		want := Source{Provider: engine.name, Kind: "web result", Title: "Compiler & tools", URL: "https://example.com", Date: "2025-01-02"}
		if err != nil || len(sources) != 1 || sources[0] != want {
			t.Fatalf("%s: %v, %v", engine.name, sources, err)
		}
	}
	if calls != 3 {
		t.Fatalf("got %d outgoing requests", calls)
	}
}

func TestEngineCredentialBoundaries(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "")
	t.Setenv("MOJEEK_API_KEY", "example-token")
	t.Setenv("AX_MOJEEK_STORAGE_RIGHTS", "")
	calls := 0
	client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "api.mojeek.com" && req.URL.Host != "api.tavily.com" {
			t.Fatal("followed a redirect with an API request")
		}
		if calls == 3 {
			return nil, errors.New("transport echoed example-token")
		}
		resp := response(req, 307, "text/html", "")
		resp.Header.Set("Location", "https://example.org/search")
		return resp, nil
	})}
	s := Search{Query: "a public topic"}
	if _, err := searchTavilyAccount(t.Context(), client, s, 1); err == nil || calls != 0 {
		t.Fatal("Tavily account request without a key")
	}
	t.Setenv("TAVILY_API_KEY", "example-token")
	if _, err := searchMojeek(t.Context(), client, s, 1); err == nil || calls != 0 {
		t.Fatal("Mojeek request without storage rights")
	}
	t.Setenv("AX_MOJEEK_STORAGE_RIGHTS", "1")
	for _, engine := range []func(context.Context, *http.Client, Search, int) ([]Source, error){searchMojeek, searchTavilyAccount, searchMojeek} {
		_, err := engine(t.Context(), client, s, 1)
		if err == nil || strings.Contains(err.Error(), "example-token") || strings.Contains(err.Error(), "api_key") {
			t.Fatal("unexpected or unredacted error")
		}
	}
	if calls != 3 {
		t.Fatalf("got %d outgoing requests", calls)
	}
}

func TestTavilyKeyedQuota(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	t.Setenv("TAVILY_API_KEY", "example-token")
	resetOriginGates(t)
	calls := 0
	client := RespectSources(&http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Authorization") == "" || req.Header.Get("X-Tavily-Access-Mode") != "" {
			t.Fatal("switched to keyless access")
		}
		resp := response(req, 429, "text/plain", "")
		resp.Header.Set("Retry-After", "120")
		return resp, nil
	})})
	for _, want := range []string{"HTTP 429", "source requested a pause"} {
		_, err := searchTavilyAccount(t.Context(), client, Search{Query: "public query"}, 1)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q, got %v", want, err)
		}
	}
	if calls != 1 {
		t.Fatalf("made %d requests while quota was exhausted", calls)
	}
}

package research

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// apiCase describes one adapter call against a saved, trimmed real response.
type apiCase struct {
	name    string
	search  func(context.Context, *http.Client, Search, int) ([]Source, error)
	fixture string
	query   Search
	count   int
	host    string
	path    string
	params  map[string]string // every one must be present and equal on the request
	// later maps the path of each follow-up request to its fixture; params are not checked for it.
	later  map[string]string
	want   []Source
	noCall bool // the adapter must answer without a request
}

func readAPIFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "api", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func runAPICases(t *testing.T, cases []apiCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				q := r.URL.Query()
				if fixture, ok := tt.later[r.URL.Path]; ok && r.URL.Host == tt.host {
					return response(r, 200, "application/json", readAPIFixture(t, fixture)), nil
				}
				if r.URL.Scheme != "https" || r.URL.Host != tt.host || r.URL.Path != tt.path || r.Method != http.MethodGet {
					t.Fatalf("unexpected request %s %s", r.Method, r.URL)
				}
				for k, v := range tt.params {
					if q.Get(k) != v {
						t.Errorf("parameter %s = %q, want %q (request %s)", k, q.Get(k), v, r.URL)
					}
				}
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("request carries credentials")
				}
				return response(r, 200, "application/json", readAPIFixture(t, tt.fixture)), nil
			})}
			got, err := tt.search(t.Context(), client, tt.query, tt.count)
			if err != nil {
				t.Fatal(err)
			}
			if tt.noCall != (calls == 0) {
				t.Fatalf("made %d requests, noCall is %v", calls, tt.noCall)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("sources\n got %#v\nwant %#v", got, tt.want)
			}
		})
	}
}

// runAPIFailures checks the error cases every adapter shares: an HTTP
// failure, a body that is not JSON, and JSON without the expected results.
func runAPIFailures(t *testing.T, cases []apiCase) {
	t.Helper()
	bodies := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"http error", 503, "busy", "HTTP 503"},
		{"rate limit", 429, "slow down", "HTTP 429"},
		{"not json", 200, "<html>blocked</html>", "invalid character"},
		{"no results member", 200, `{"unexpected":true}`, ""},
	}
	for _, tt := range cases {
		if tt.noCall {
			continue
		}
		for _, b := range bodies {
			t.Run(tt.name+"/"+b.name, func(t *testing.T) {
				client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
					return response(r, b.status, "application/json", b.body), nil
				})}
				got, err := tt.search(t.Context(), client, tt.query, tt.count)
				if err == nil || got != nil {
					t.Fatalf("accepted %s: %v %v", b.name, got, err)
				}
				if !strings.Contains(err.Error(), b.want) {
					t.Errorf("error %q lacks %q", err, b.want)
				}
			})
		}
	}
}

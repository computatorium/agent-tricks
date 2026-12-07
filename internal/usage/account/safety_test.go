package account

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

// credentialFiles makes a login of each harness whose credential files cannot be read.
func credentialFiles(h *harness) []string {
	paths := []string{
		h.write(".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"`+secret+`"}}`),
		h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`),
		h.write(".gemini/oauth_creds.json", `{"access_token":"`+secret+`"}`),
	}
	for _, path := range paths {
		if err := os.Chmod(path, 0); err != nil {
			h.t.Fatal(err)
		}
	}
	h.write(".claude.json", `{"oauthAccount":{"emailAddress":"a@example.test"}}`)
	return paths
}

func TestOfflineAndDisabledNeverQueryOrReadCredentials(t *testing.T) {
	tests := []struct {
		name    string
		offline bool
		enabled bool
	}{{"offline", true, true}, {"disabled", false, false}, {"both", true, false}}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.opts.GOOS = "darwin"
			h.opts.Offline, h.opts.Enabled = test.offline, test.enabled
			credentialFiles(h)
			var requests atomic.Int32
			for _, id := range []string{"anthropic", "openai", "google"} {
				h.serve(id, func(http.ResponseWriter, *http.Request) { requests.Add(1) })
			}
			h.env["OPENAI_ADMIN_KEY"] = "sk-admin-" + secret
			h.opts.Run = func(context.Context, []string) ([]byte, error) {
				t.Error("the keychain was asked while offline")
				return nil, os.ErrPermission
			}
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			accounts := tracker.Accounts()
			if requests.Load() != 0 {
				t.Errorf("%d requests were made", requests.Load())
			}
			for _, key := range []string{"openai/codex", "google/gemini"} {
				if state := find(t, accounts, key).Reading.State; state != usage.ReadingOffline {
					t.Errorf("%s state = %q, want offline", key, state)
				}
			}
		})
	}
}

func TestThrottleAndStaleRetention(t *testing.T) {
	h := newHarness(t)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`)
	var calls atomic.Int32
	var status atomic.Int32
	status.Store(200)
	h.serve("openai", func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if code := int(status.Load()); code != 200 {
			w.WriteHeader(code)
			return
		}
		io.WriteString(w, `{"plan_type":"plus","rate_limit":{"primary_window":{"limit_window_seconds":18000,"used_percent":42,"reset_at":4102444800}}}`)
	})
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	tracker.Poll(context.Background(), at(110))
	if calls.Load() != 1 {
		t.Fatalf("calls after 100 and 110 = %d, want 1", calls.Load())
	}
	previous := find(t, tracker.Accounts(), "openai/codex").Reading
	version := tracker.Version()
	status.Store(401)
	tracker.Poll(context.Background(), at(161))
	if calls.Load() != 2 {
		t.Fatalf("calls after 161 = %d, want 2", calls.Load())
	}
	stale := find(t, tracker.Accounts(), "openai/codex").Reading
	if stale.State != usage.ReadingStale || stale.Error != msgDenied {
		t.Errorf("state %q error %q", stale.State, stale.Error)
	}
	if len(stale.Windows) != 1 || stale.Windows[0] != previous.Windows[0] || !stale.Seen.Equal(previous.Seen) {
		t.Errorf("the previous reading was not kept: %+v", stale)
	}
	if tracker.Version() == version {
		t.Error("the version did not change when the reading went stale")
	}
	status.Store(500)
	tracker.Poll(context.Background(), at(170))
	if calls.Load() != 2 {
		t.Error("a failed poll was retried inside the interval")
	}
	tracker.Poll(context.Background(), at(230))
	if got := find(t, tracker.Accounts(), "openai/codex").Reading.Error; got != "account endpoint returned HTTP 500" {
		t.Errorf("error = %q", got)
	}
}

func TestNothingHeldIsUnavailable(t *testing.T) {
	h := newHarness(t)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`)
	h.serve("openai", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	reading := find(t, tracker.Accounts(), "openai/codex").Reading
	if reading.State != usage.ReadingUnavailable || reading.Error != "account endpoint returned HTTP 502" {
		t.Errorf("reading = %+v", reading)
	}
}

func TestMissingTokenSendsNothing(t *testing.T) {
	tests := []struct{ name, auth string }{
		{"no tokens object", `{}`},
		{"empty token", `{"tokens":{"access_token":""}}`},
		{"no file", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			if test.auth != "" {
				h.write(".codex/auth.json", test.auth)
			} else {
				h.write(".codex/config.toml", "")
				h.write(".codex/auth.json", "not json")
			}
			var requests atomic.Int32
			h.serve("openai", func(http.ResponseWriter, *http.Request) { requests.Add(1) })
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			if requests.Load() != 0 {
				t.Errorf("%d requests were sent without a token", requests.Load())
			}
			if got := find(t, tracker.Accounts(), "openai/codex").Reading.Error; got != msgNotSignedIn {
				t.Errorf("error = %q", got)
			}
		})
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	h := newHarness(t)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`)
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("the credential followed a redirect")
		}
	}))
	t.Cleanup(other.Close)
	h.serve("openai", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) })
	// A caller's own client must not weaken the rule.
	h.opts.Client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	if elsewhere.Load() != 0 {
		t.Errorf("the redirect target was reached %d times", elsewhere.Load())
	}
	if got := find(t, tracker.Accounts(), "openai/codex").Reading.Error; got != msgUnreachable {
		t.Errorf("error = %q", got)
	}
}

// recorder answers every request itself and remembers where it was sent.
type recorder struct {
	mu     sync.Mutex
	routes map[string]bool
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.routes[req.URL.Scheme+"://"+req.URL.Host+req.URL.Path] = true
	r.mu.Unlock()
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"is_management_key":true},"cloudaicompanionProject":"test"}`)), Header: http.Header{}, Request: req}, nil
}

func TestCredentialsGoOnlyToRegisteredHosts(t *testing.T) {
	h := newHarness(t)
	h.opts.BaseURL = nil
	h.write(".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"`+secret+`"}}`)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`)
	h.write(".gemini/oauth_creds.json", `{"access_token":"`+secret+`"}`)
	wantRoutes := map[string]bool{}
	for _, info := range provider.All() {
		if len(info.Endpoints) > 0 {
			for _, endpoint := range info.Endpoints {
				wantRoutes["https://"+info.Host+endpoint.Path] = true
				for _, name := range endpoint.Env {
					h.env[name] = secret
				}
			}
			h.env[info.KeyEnv[0]] = secret
		}
	}
	for _, route := range []string{"api.anthropic.com/api/oauth/usage", "chatgpt.com/backend-api/wham/usage", "cloudcode-pa.googleapis.com/v1internal:loadCodeAssist", "cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota"} {
		wantRoutes["https://"+route] = true
	}
	rec := &recorder{routes: map[string]bool{}}
	h.opts.Client = &http.Client{Transport: rec}
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	if !maps.Equal(rec.routes, wantRoutes) {
		t.Errorf("credential routes = %v, want %v", rec.routes, wantRoutes)
	}
}

func TestEndpointURLRefusesForeignHost(t *testing.T) {
	tracker := newHarness(t).tracker()
	if _, err := tracker.endpointURL(request{provider: "openai", path: "@evil.example.test/x"}); err == nil {
		t.Error("a path that changes the host was accepted")
	}
	if _, err := tracker.endpointURL(request{provider: "nobody", path: "/v1"}); err == nil {
		t.Error("an unregistered provider was accepted")
	}
	got, err := tracker.endpointURL(request{provider: "openai", login: true, path: "/backend-api/wham/usage"})
	if err != nil || got != "https://chatgpt.com/backend-api/wham/usage" {
		t.Errorf("url = %q, %v", got, err)
	}
}

func TestNoSecretInAccountsOrErrors(t *testing.T) {
	h := newHarness(t)
	credentialFilesReadable(h)
	h.env["OPENROUTER_API_KEY"] = secret
	h.serve("openai", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	h.serve("openrouter", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	for _, account := range tracker.Accounts() {
		for _, field := range []string{account.Key, account.Label, account.Source, account.Plan, account.Reading.Error} {
			if containsSecret(field) {
				t.Errorf("account %s exposes the credential: %q", account.Key, field)
			}
		}
	}
	for _, path := range []string{filepath.Join(h.home, "cache")} {
		if _, err := os.Stat(path); err == nil {
			entries, _ := os.ReadDir(path)
			if len(entries) != 0 {
				t.Errorf("polling wrote %v", entries)
			}
		}
	}
}

func credentialFilesReadable(h *harness) {
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`","account_id":"acct"}}`)
}

func containsSecret(s string) bool { return strings.Contains(s, secret) }

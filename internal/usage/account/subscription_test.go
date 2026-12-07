package account

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agenttricks/internal/usage"
)

func TestCodexNormalizesWindows(t *testing.T) {
	h := newHarness(t)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`","account_id":"acct"}}`)
	h.serve("openai", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/wham/usage" || r.Header.Get("ChatGPT-Account-Id") != "acct" ||
			r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("unexpected request %s with headers %v", r.URL.Path, r.Header)
		}
		io.WriteString(w, `{"plan_type":"plus","rate_limit":{"primary_window":{"limit_window_seconds":18000,"used_percent":42,"reset_at":4102444800},
			"secondary_window":{"limit_window_seconds":604800,"used_percent":130,"reset_at":4102444800}},
			"credits":{"has_credits":true,"unlimited":false,"balance":"12.5"}}`)
	})
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	account := find(t, tracker.Accounts(), "openai/codex")
	if account.Plan != "plus" || account.Reading.State != usage.ReadingLive {
		t.Fatalf("plan %q state %q", account.Plan, account.Reading.State)
	}
	windows := account.Reading.Windows
	if len(windows) != 2 || windows[0].Minutes != 300 || windows[0].Used != 0.42 || windows[0].Label != usage.LabelFiveHour {
		t.Errorf("primary window = %+v", windows)
	}
	if windows[1].Label != usage.LabelWeekly || windows[1].Used != 1 {
		t.Errorf("secondary window = %+v", windows[1])
	}
	credit := account.Reading.Credits[0]
	if !credit.HasBalance || credit.Balance != 12.5 || !credit.Enabled || credit.Unit != "credits" {
		t.Errorf("credit = %+v", credit)
	}
}

func TestCodexUnrecognizedShapes(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"no rate limit", `{"plan_type":"plus"}`, "account did not report Codex limits"},
		{"no windows", `{"rate_limit":{}}`, "account did not report Codex limit windows"},
		{"zero length window", `{"rate_limit":{"primary_window":{"limit_window_seconds":0}}}`, "account did not report Codex limit windows"},
		{"not an object", `[1]`, msgUnrecognized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`)
			h.serve("openai", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, test.body) })
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			reading := find(t, tracker.Accounts(), "openai/codex").Reading
			if reading.State != usage.ReadingUnavailable || reading.Error != test.want {
				t.Errorf("state %q error %q, want %q", reading.State, reading.Error, test.want)
			}
		})
	}
}

func TestGoogleProjectThenQuota(t *testing.T) {
	h := newHarness(t)
	h.write(".gemini/oauth_creds.json", `{"access_token":"`+secret+`"}`)
	var bodies []map[string]any
	h.serve("google", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies = append(bodies, body)
		switch r.URL.Path {
		case "/v1internal:loadCodeAssist":
			io.WriteString(w, `{"cloudaicompanionProject":"project","currentTier":{"name":"Pro"}}`)
		case "/v1internal:retrieveUserQuota":
			io.WriteString(w, `{"buckets":[{"modelId":"gemini","remainingFraction":0.7,"tokenType":"REQUESTS","resetTime":"2026-11-19T00:00:00Z"},{"remainingFraction":2}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	account := find(t, tracker.Accounts(), "google/gemini")
	if account.Plan != "Pro" || len(bodies) != 2 {
		t.Fatalf("plan %q after %d requests", account.Plan, len(bodies))
	}
	meta := bodies[0]["metadata"].(map[string]any)
	if meta["ideType"] != "IDE_UNSPECIFIED" || meta["pluginType"] != "GEMINI" {
		t.Errorf("load body = %v", bodies[0])
	}
	if bodies[1]["project"] != "project" || len(bodies[1]) != 1 {
		t.Errorf("quota body = %v", bodies[1])
	}
	windows := account.Reading.Windows
	if len(windows) != 2 || windows[0].Label != "gemini · REQUESTS" || windows[1].Label != "quota" {
		t.Fatalf("windows = %+v", windows)
	}
	if got := windows[0].Used; got < 0.299 || got > 0.301 {
		t.Errorf("used = %v, want 0.3", got)
	}
	if windows[1].Used != 0 || windows[0].Resets.IsZero() {
		t.Errorf("clamping or reset time wrong: %+v", windows)
	}
}

func TestGoogleWithoutProject(t *testing.T) {
	h := newHarness(t)
	h.write(".gemini/oauth_creds.json", `{"access_token":"`+secret+`"}`)
	h.serve("google", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{}`) })
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	if got := find(t, tracker.Accounts(), "google/gemini").Reading.Error; got != "Google account has no Code Assist project" {
		t.Errorf("error = %q", got)
	}
}

const claudeUsage = `{"limits":[
	{"kind":"session","percent":25,"resets_at":"2026-11-18T15:00:00Z"},
	{"kind":"weekly_all","percent":50,"resets_at":"2026-11-20T15:00:00Z"},
	{"kind":"weekly_model","percent":10,"scope":{"model":{"display_name":"Opus"}}}],
	"promo_credits":{}}`

func TestClaudeLiveFromCredentialsFile(t *testing.T) {
	h := newHarness(t)
	h.write(".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"`+secret+`","subscriptionType":"max"}}`)
	h.serve("anthropic", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oauth/usage" || r.Header.Get("anthropic-beta") != "oauth-2025-04-20" ||
			r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("unexpected request %s %v", r.URL.Path, r.Header)
		}
		io.WriteString(w, claudeUsage)
	})
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	account := find(t, tracker.Accounts(), "anthropic/claude")
	if account.Plan != "max" || len(account.Reading.Windows) != 3 {
		t.Fatalf("plan %q windows %+v", account.Plan, account.Reading.Windows)
	}
	if w := account.Reading.Windows[2]; w.Label != "Opus" || w.Minutes != usage.WeekMinutes {
		t.Errorf("scoped window = %+v", w)
	}
	if history := tracker.History(); len(history) != 2 || history[0].Plan != "max" || history[1].Minutes != usage.WeekMinutes {
		t.Errorf("only the 5-hour and weekly windows are kept: %+v", history)
	}
}

func TestClaudeKeychain(t *testing.T) {
	tests := []struct {
		name     string
		goos     string
		file     bool
		wantRuns int
		wantErr  string
	}{
		{"macOS without file asks the keychain", "darwin", false, 1, ""},
		{"macOS with file does not", "darwin", true, 0, ""},
		{"linux never does", "linux", false, 0, msgNotSignedIn},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.opts.GOOS = test.goos
			h.write(".claude.json", `{"oauthAccount":{"emailAddress":"a@example.test","organizationType":"claude_max"}}`)
			h.write(".claude/settings.json", `{}`)
			if test.file {
				h.write(".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"`+secret+`"}}`)
			}
			var runs atomic.Int32
			h.opts.Run = func(ctx context.Context, argv []string) ([]byte, error) {
				runs.Add(1)
				if want := "security find-generic-password -s Claude Code-credentials -w"; strings.Join(argv, " ") != want {
					t.Errorf("argv = %v", argv)
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Error("keychain lookup has no deadline")
				}
				return []byte(`{"claudeAiOauth":{"accessToken":"` + secret + `"}}`), nil
			}
			h.serve("anthropic", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, claudeUsage) })
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			reading := find(t, tracker.Accounts(), "anthropic/claude").Reading
			if int(runs.Load()) != test.wantRuns {
				t.Errorf("keychain lookups = %d, want %d", runs.Load(), test.wantRuns)
			}
			if test.wantErr != "" && reading.Error != test.wantErr {
				t.Errorf("error = %q, want %q", reading.Error, test.wantErr)
			}
			if test.wantErr == "" && reading.State != usage.ReadingLive {
				t.Errorf("state = %q, error %q", reading.State, reading.Error)
			}
		})
	}
}

// The vectors were computed with shasum -a 256 over the bytes shown; the
// formula was read from Claude Code 2.1.329.
func TestClaudeKeychainService(t *testing.T) {
	tests := []struct{ dir, want string }{
		{"", "Claude Code-credentials"},
		{"/Users/test/.claude-work", "Claude Code-credentials-03abf0ee"},
		{"/Users/test/.claude-work/", "Claude Code-credentials-8bd6f0f5"},
		{"/Users/test/.claude", "Claude Code-credentials-462977e4"},
		{"/Users/test/café", "Claude Code-credentials-ec5578f1"},
		{"/Users/test/café", "Claude Code-credentials-ec5578f1"}, // NFC first
	}
	for _, test := range tests {
		if got := ClaudeKeychainService(test.dir); got != test.want {
			t.Errorf("ClaudeKeychainService(%q) = %q, want %q", test.dir, got, test.want)
		}
	}
	for user, want := range map[string]string{"alice": "alice", "a.b_c-1": "a.b_c-1", "": "claude-code-user", "a b": "claude-code-user", "é": "claude-code-user"} {
		if got := ClaudeKeychainAccount(user); got != want {
			t.Errorf("ClaudeKeychainAccount(%q) = %q, want %q", user, got, want)
		}
	}
}

// A Claude account in its own directory keeps its macOS login under the
// hashed service, so it is queried live like the default one.
func TestClaudeKeychainForCustomDirectories(t *testing.T) {
	tests := []struct {
		name    string
		env     string // CLAUDE_CONFIG_DIR as written, relative to home; "" unset
		extra   bool
		service func(home string) string
	}{
		{"extra directory", "", true, func(home string) string { return ClaudeKeychainService(filepath.Join(home, "work")) }},
		{"environment hashes the raw value", "work/", false, func(home string) string { return ClaudeKeychainService(filepath.Join(home, "work") + "/") }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.opts.GOOS = "darwin"
			work := filepath.Join(h.home, "work")
			if test.extra {
				h.opts.ExtraDirs = map[string][]string{"claude": {work}}
			}
			if test.env != "" {
				h.env["CLAUDE_CONFIG_DIR"] = filepath.Join(h.home, test.env) + "/"
			}
			h.write("work/.claude.json", `{"oauthAccount":{"emailAddress":"w@example.test","organizationType":"claude_max"}}`)
			var services []string
			h.opts.Run = func(_ context.Context, argv []string) ([]byte, error) {
				services = append(services, argv[3])
				return []byte(`{"claudeAiOauth":{"accessToken":"` + secret + `"}}`), nil
			}
			h.serve("anthropic", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, claudeUsage) })
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			if want := test.service(h.home); len(services) != 1 || services[0] != want {
				t.Errorf("keychain services = %q, want [%q]", services, want)
			}
			for _, account := range tracker.Accounts() {
				if account.Label == "w@example.test" && account.Reading.State != usage.ReadingLive {
					t.Errorf("state = %q, error %q", account.Reading.State, account.Reading.Error)
				}
			}
		})
	}
}

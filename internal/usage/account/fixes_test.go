package account

import (
	"context"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

// A variable another provider's own list claims is never sent to a
// provider that merely lists it in the configuration.
func TestConfiguredKeyClaimedByAnotherProviderIsRefused(t *testing.T) {
	h := newHarness(t)
	h.env["ANTHROPIC_API_KEY"] = "sk-ant-" + secret
	h.env["MY_ROUTER_KEY"] = "or-" + secret
	h.opts.ExtraKeys = map[string][]string{"openrouter": {"ANTHROPIC_API_KEY", "MY_ROUTER_KEY"}}
	var seen []string
	h.serve("openrouter", func(_ http.ResponseWriter, r *http.Request) { seen = append(seen, r.Header.Get("Authorization")) })
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	for _, auth := range seen {
		if strings.Contains(auth, "sk-ant-") {
			t.Fatalf("an Anthropic key reached OpenRouter: %q", auth)
		}
	}
	if len(seen) != 1 {
		t.Errorf("requests %v, want one with the user's own variable", seen)
	}
	if got := tracker.RefusedKeys(); !slices.Equal(got, []string{"openrouter=ANTHROPIC_API_KEY"}) {
		t.Errorf("refused %v", got)
	}
	for _, account := range tracker.Accounts() {
		if account.Provider == "openrouter" && account.Label == "ANTHROPIC_API_KEY" {
			t.Errorf("the refused variable became an account: %+v", account)
		}
	}
}

// A live query never replaces the tier the account entry names with a
// placeholder or a coarser type.
func TestLiveClaudeQueryKeepsTheCatalogTier(t *testing.T) {
	for _, credentials := range []string{`{"claudeAiOauth":{"accessToken":"` + secret + `"}}`,
		`{"claudeAiOauth":{"accessToken":"` + secret + `","subscriptionType":"max"}}`} {
		h := newHarness(t)
		h.write(".claude/.credentials.json", credentials)
		h.write(".claude.json", `{"oauthAccount":{"emailAddress":"a@example.test","organizationRateLimitTier":"default_claude_max_20x"}}`)
		h.serve("anthropic", func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"five_hour":{"utilization":10,"resets_at":"2099-01-01T00:00:00Z"}}`)
		})
		tracker := h.tracker()
		tracker.Poll(context.Background(), at(100))
		account := find(t, tracker.Accounts(), "anthropic/claude")
		if account.Reading.State != usage.ReadingLive || account.Plan != "ultra" {
			t.Errorf("state %q plan %q, want live and ultra", account.Reading.State, account.Plan)
		}
	}
}

// Cached usage already in the history is not appended again after live
// samples, and the file is not rewritten or the version bumped for it.
func TestCachedUsageIsNotRecordedAgain(t *testing.T) {
	h := newHarness(t)
	h.opts.UseCache = true
	h.write(".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"`+secret+`"}}`)
	h.write(".claude.json", `{"oauthAccount":{"organizationType":"claude_max"},"cachedUsageUtilization":{"fetchedAtMs":1000000,"utilization":{"five_hour":{"utilization":5,"resets_at":"2099-01-01T00:00:00Z"}}}}`)
	var tick atomic.Int32
	h.serve("anthropic", func(w http.ResponseWriter, _ *http.Request) {
		tick.Add(1)
		io.WriteString(w, `{"five_hour":{"utilization":`+string(rune('1'+tick.Load()))+`0,"resets_at":"2099-01-01T00:00:00Z"}}`)
	})
	tracker := h.tracker()
	for i := range 12 {
		tracker.Poll(context.Background(), at(100+int64(i)*61))
	}
	cached := 0
	for _, sample := range tracker.History() {
		if sample.Time.UnixMilli() == 1000000 {
			cached++
		}
	}
	if cached != 1 {
		t.Fatalf("the cached reading is in the history %d times", cached)
	}
	before := tracker.Version()
	info, _ := os.Stat(tracker.history.path)
	tracker.noteLocalForTest()
	after, _ := os.Stat(tracker.history.path)
	if tracker.Version() != before || !after.ModTime().Equal(info.ModTime()) {
		t.Error("a note of the unchanged cache bumped the version or rewrote the file")
	}
}

func (t *Tracker) noteLocalForTest() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.noteLocal()
}

// Offline, no credential variable is read and no credential file is opened.
func TestOfflineNeverAsksForACredentialValue(t *testing.T) {
	h := newHarness(t)
	paths := credentialFiles(h)
	h.write(".claude.json", `{"oauthAccount":{"emailAddress":"a@example.test"},"primaryApiKey":"`+secret+`"}`)
	h.env["ANTHROPIC_API_KEY"] = "sk-ant-" + secret
	h.env["OPENAI_ADMIN_KEY"] = "sk-admin-" + secret
	h.env["OPENROUTER_API_KEY"] = "or-" + secret
	h.env["MY_KEY"] = secret
	h.opts.ExtraKeys = map[string][]string{"deepseek": {"MY_KEY"}}
	h.opts.Offline = true
	credentialVars := map[string]bool{"MY_KEY": true}
	for _, info := range provider.All() {
		for _, name := range info.KeyEnv {
			credentialVars[name] = true
		}
		for _, endpoint := range info.Endpoints {
			for _, name := range endpoint.Env {
				credentialVars[name] = true
			}
		}
	}
	var asked []string
	h.opts.Env = func(name string) string {
		asked = append(asked, name)
		return h.env[name]
	}
	h.opts.Has = func(name string) bool { _, ok := h.env[name]; return ok }
	tracker := NewTracker(h.opts)
	tracker.Poll(context.Background(), at(100))
	accounts := tracker.Accounts()
	tracker.Resolve("claude", h.home+"/.claude", "anthropic")
	tracker.Resolve("codex", h.home+"/.codex", "openai")
	tracker.Resolve("pi", h.home+"/.pi", "openai")
	for _, name := range asked {
		if credentialVars[name] {
			t.Errorf("the value of %s was read offline", name)
		}
	}
	for _, path := range paths {
		if err := os.Chmod(path, 0o600); err != nil { // the files were unreadable: a read would have failed quietly
			t.Fatal(err)
		}
	}
	if len(accounts) < 6 {
		t.Errorf("offline accounts %v: key variables should still be listed by name", keys(accounts))
	}
	for _, account := range accounts {
		if strings.Contains(account.Key+account.Label+account.Source+account.Plan, secret) {
			t.Errorf("a secret leaked into %+v", account)
		}
	}
}

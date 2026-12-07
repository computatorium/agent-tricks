package account

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/usage"
)

func TestDiscoversEveryLogin(t *testing.T) {
	h := newHarness(t)
	h.write(".claude/settings.json", `{}`)
	h.write(".claude.json", `{"oauthAccount":{"emailAddress":"me@example.test","organizationType":"claude_max"}}`)
	h.write("work/.claude.json", `{"oauthAccount":{"organizationName":"Acme","organizationType":"claude_pro"}}`)
	h.write("api-only/settings.json", `{}`)
	h.write(".codex/auth.json", `{}`)
	h.write("codex-two/auth.json", `{}`)
	h.write(".gemini/oauth_creds.json", `{}`)
	h.opts.ExtraDirs = map[string][]string{"claude": {filepath.Join(h.home, "api-only"), "~/work", filepath.Join(h.home, "work") + "/"}, "codex": {"~/codex-two"}}
	accounts := h.tracker().Accounts()
	byLabel := map[string]usage.Account{}
	for _, account := range accounts {
		byLabel[account.Label] = account
	}
	for _, label := range []string{"me@example.test", "Acme", "codex", "codex-two", "gemini"} {
		if _, ok := byLabel[label]; !ok {
			t.Errorf("no account labelled %q among %v", label, keys(accounts))
		}
	}
	if len(accounts) != 5 {
		t.Errorf("accounts = %v, want 5 (the API-only directory and the repeated one add none)", keys(accounts))
	}
	if got := byLabel["me@example.test"]; got.Key != "anthropic/claude" || got.Plan != "max" || got.Harness != "claude" ||
		got.Kind != usage.AccountSubscription || !strings.Contains(got.Source, ".credentials.json") {
		t.Errorf("default login = %+v", got)
	}
	if got := byLabel["Acme"]; !strings.HasPrefix(got.Key, "anthropic/work-") || got.Plan != "pro" {
		t.Errorf("work login = %+v", got)
	}
	seen := map[string]bool{}
	for _, account := range accounts {
		if seen[account.Key] {
			t.Errorf("duplicate key %q", account.Key)
		}
		seen[account.Key] = true
	}
}

func TestKeyAccounts(t *testing.T) {
	h := newHarness(t)
	h.env["OPENAI_API_KEY"] = secret
	h.env["OPENAI_ADMIN_KEY"] = "sk-admin-" + secret
	h.env["MY_COPY"] = secret // a second name for the same key: one account
	h.env["GROQ_API_KEY"] = "m-" + secret
	h.opts.ExtraKeys = map[string][]string{"openai": {"MY_COPY", "UNSET_NAME"}}
	accounts := h.tracker().Accounts()
	if len(accounts) != 3 {
		t.Fatalf("accounts = %v", keys(accounts))
	}
	var openaiKeys []usage.Account
	for _, account := range accounts {
		if account.Provider == "openai" {
			openaiKeys = append(openaiKeys, account)
		}
		if account.Kind != usage.AccountAPI || strings.Contains(account.Key, secret) || !strings.Contains(account.Key, "/key-") {
			t.Errorf("account %+v", account)
		}
	}
	if len(openaiKeys) != 2 {
		t.Fatalf("openai accounts = %+v", openaiKeys)
	}
	shared := openaiKeys[0]
	if !strings.Contains(shared.Source, "MY_COPY") || !strings.Contains(shared.Source, "OPENAI_API_KEY") || shared.Label != "MY_COPY" {
		t.Errorf("shared key account = %+v", shared)
	}
	again := newHarness(t)
	again.env["OPENAI_API_KEY"] = secret
	if got := again.tracker().Accounts()[0].Key; got != shared.Key {
		t.Errorf("key %q is not stable: %q", shared.Key, got)
	}
}

func TestFingerprintIsShortAndOneWay(t *testing.T) {
	got := fingerprint(secret)
	if len(got) != 6 || strings.Contains(got, secret) || got == fingerprint(secret+"x") {
		t.Errorf("fingerprint = %q", got)
	}
}

func TestResolve(t *testing.T) {
	h := newHarness(t)
	h.write(".claude/settings.json", `{}`)
	h.write(".claude.json", `{"oauthAccount":{"emailAddress":"me@example.test"}}`)
	h.write("other/.claude.json", `{}`)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"test"}}`)
	h.write("codex-key/config.toml", ``)
	h.write(".gemini/oauth_creds.json", `{}`)
	tests := []struct {
		name, harness, root, provider string
		env                           map[string]string
		wantKey                       string
		wantBilling                   usage.Billing
	}{
		{"claude login", "claude", filepath.Join(h.home, ".claude"), "anthropic", nil, "anthropic/claude", usage.BillingSubscription},
		{"claude without login", "claude", filepath.Join(h.home, "other"), "anthropic", nil, "", usage.BillingUnknown},
		{"claude to another provider", "claude", filepath.Join(h.home, ".claude"), "openai", nil, "", usage.BillingUnknown},
		{"codex login", "codex", filepath.Join(h.home, ".codex"), "openai", nil, "openai/codex", usage.BillingSubscription},
		{"codex with api key in environment", "codex", filepath.Join(h.home, ".codex"), "openai", map[string]string{"OPENAI_API_KEY": "x"}, "openai/codex", usage.BillingUnknown},
		{"claude on an api key only", "claude", filepath.Join(h.home, "other"), "anthropic", map[string]string{"ANTHROPIC_API_KEY": "x"}, "", usage.BillingMetered},
		{"claude login and api key", "claude", filepath.Join(h.home, ".claude"), "anthropic", map[string]string{"ANTHROPIC_API_KEY": "x"}, "anthropic/claude", usage.BillingUnknown},
		{"pi on a provider key", "pi", filepath.Join(h.home, ".pi"), "openai", map[string]string{"OPENAI_API_KEY": "x"}, "", usage.BillingMetered},
		{"codex without login", "codex", filepath.Join(h.home, "codex-key"), "openai", nil, "", usage.BillingUnknown},
		{"gemini", "gemini", filepath.Join(h.home, ".gemini"), "google", nil, "google/gemini", usage.BillingUnknown},
		{"unknown harness", "pi", filepath.Join(h.home, ".pi"), "openai", nil, "", usage.BillingUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for name, value := range test.env {
				h.env[name] = value
			}
			defer func() {
				for name := range test.env {
					delete(h.env, name)
				}
			}()
			tracker := h.tracker()
			key, billing := tracker.Resolve(test.harness, test.root, test.provider)
			if key != test.wantKey || billing != test.wantBilling {
				t.Errorf("Resolve = %q, %q; want %q, %q", key, billing, test.wantKey, test.wantBilling)
			}
		})
	}
}

func TestOfflineCodexMarkerHasUnknownBilling(t *testing.T) {
	h := newHarness(t)
	h.opts.Offline = true
	for _, auth := range []string{`{"auth_mode":"apikey"}`, `{"tokens":{"access_token":"test"}}`} {
		h.write(".codex/auth.json", auth)
		if _, billing := h.tracker().Resolve("codex", filepath.Join(h.home, ".codex"), "openai"); billing != usage.BillingUnknown {
			t.Errorf("offline billing = %s", billing)
		}
	}
}

func TestResolveNeverReadsCredentials(t *testing.T) {
	h := newHarness(t)
	for _, path := range credentialFiles(h) {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	tracker := h.tracker()
	if key, _ := tracker.Resolve("claude", filepath.Join(h.home, ".claude"), "anthropic"); key != "anthropic/claude" {
		t.Errorf("key = %q", key)
	}
}

// With CLAUDE_CONFIG_DIR set, the logs read that directory instead of the
// default, so the accounts list it instead too; ~/.config/claude is listed
// because the logs read it.
func TestEnvironmentDirectoryReplacesTheDefaultAccount(t *testing.T) {
	h := newHarness(t)
	h.write(".claude/.credentials.json", `{}`)
	h.write("work/.credentials.json", `{}`)
	h.write(".config/claude/.credentials.json", `{}`)
	h.env["CLAUDE_CONFIG_DIR"] = filepath.Join(h.home, "work")
	tracker := h.tracker()
	got := keys(tracker.Accounts())
	if len(got) != 2 || slices.Contains(got, "anthropic/claude") {
		t.Fatalf("accounts %v", got)
	}
	for _, root := range []string{"work", ".config/claude"} {
		key, _ := tracker.Resolve("claude", filepath.Join(h.home, root), "anthropic")
		if key != "" && !slices.Contains(got, key) {
			t.Errorf("%s resolves to %q, which is not an account (%v)", root, key, got)
		}
	}
}

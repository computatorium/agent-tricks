package dash

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/login"
	"agenttricks/internal/settings"
	"agenttricks/internal/usage/app"
)

// ax dash --offline reads no credential (R13): the accounts it lists come
// from the registry alone, so the sign-in files that name each account are
// never read. Each file below names its account; a label taken from one
// would prove it was read.
func TestOfflineDashListsAccountsWithoutReadingLogins(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	t.Setenv(dirs.ConfigVariable, filepath.Join(dir, "config"))
	t.Setenv(dirs.StateVariable, filepath.Join(dir, "state"))
	t.Setenv("AX_CACHE_DIR", filepath.Join(dir, "cache"))
	// The id_token's payload is {"email":"sentinel@codex.test"}.
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), `{"tokens":{"id_token":"e30.eyJlbWFpbCI6InNlbnRpbmVsQGNvZGV4LnRlc3QifQ.sig"}}`)
	writeFile(t, filepath.Join(home, ".pi", "agent", "auth.json"), `{"sentinel-provider":{}}`)
	writeFile(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":{"emailAddress":"sentinel@claude.test"}}`)

	online, err := login.New(login.Options{Home: home, GOOS: "linux", User: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	if text := labels(t, online); !strings.Contains(text, "sentinel@codex.test") || !strings.Contains(text, "sentinel-provider") {
		t.Fatalf("online labels = %q; the fixture names no account", text)
	}

	session, err := app.Open(app.Config{
		Home: home, GOOS: "linux", CacheDir: filepath.Join(dir, "cache", "usage"), Now: func() time.Time { return now },
		Env:      func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Client:   &http.Client{Transport: failTransport{t}}, Offline: true,
	}.WithSettings(settings.Default()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() }) // the cache is not under test here
	accounts := realAccounts(session.Config(), dir)
	if text := labels(t, accounts); strings.Contains(text, "sentinel") {
		t.Errorf("offline labels = %q: a login file was read", text)
	}
}

// labels is every label and login state the accounts show.
func labels(t *testing.T, accounts Accounts) string {
	t.Helper()
	status, err := accounts.Status("")
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, h := range status {
		for _, listed := range h.Accounts {
			text = append(text, listed.Label, listed.Identity.Email, strings.Join(listed.Identity.Providers, ","), string(listed.Login))
		}
	}
	return strings.Join(text, " ")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

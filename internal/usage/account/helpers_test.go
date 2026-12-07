package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

const secret = "tok-secret-value"

// harness is a hermetic Tracker: a temporary home, a fake environment and
// httptest servers instead of the network.
type harness struct {
	t    *testing.T
	home string
	env  map[string]string
	opts Options
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	home := t.TempDir()
	h := &harness{t: t, home: home, env: map[string]string{}}
	h.opts = Options{Home: home, Now: func() time.Time { return at(100) }, GOOS: "linux", Enabled: true, CacheDir: filepath.Join(home, "cache"),
		BaseURL: map[string]string{},
		Run: func(_ context.Context, argv []string) ([]byte, error) {
			t.Errorf("unexpected command %v", argv)
			return nil, os.ErrPermission
		}}
	return h
}

func (h *harness) write(rel, content string) string {
	h.t.Helper()
	path := filepath.Join(h.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// serve makes a server for a provider and points the tracker at it.
func (h *harness) serve(providerID string, handler http.HandlerFunc) *httptest.Server {
	h.t.Helper()
	server := httptest.NewServer(handler)
	h.t.Cleanup(server.Close)
	h.opts.BaseURL[providerID] = server.URL
	return server
}

func (h *harness) tracker() *Tracker {
	h.opts.Env = func(name string) string { return h.env[name] }
	return NewTracker(h.opts)
}

func at(seconds int64) time.Time { return time.Unix(seconds, 0) }

// find returns the account with the key.
func find(t *testing.T, accounts []usage.Account, key string) usage.Account {
	t.Helper()
	for _, account := range accounts {
		if account.Key == key {
			return account
		}
	}
	t.Fatalf("no account %q in %v", key, keys(accounts))
	return usage.Account{}
}

func keys(accounts []usage.Account) []string {
	var out []string
	for _, account := range accounts {
		out = append(out, account.Key)
	}
	return out
}

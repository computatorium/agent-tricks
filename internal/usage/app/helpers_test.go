package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

// now is the fixed clock of every test: noon, local time.
var now = time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local)

type fixture struct {
	t      *testing.T
	home   string
	cache  string
	env    map[string]string
	out    bytes.Buffer
	errOut bytes.Buffer
	client *http.Client
	json   bool
}

// failingTransport fails the test on any request.
type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("unexpected request to %s", r.URL)
	return nil, os.ErrPermission
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, home: filepath.Join(dir, "home"), cache: filepath.Join(dir, "cache", "usage"), env: map[string]string{}}
	f.client = &http.Client{Transport: failingTransport{t}}
	t.Setenv("AX_CACHE_DIR", filepath.Dir(f.cache))
	return f
}

// recordPi writes one Pi request of 1000 input and 500 output tokens that
// the harness priced at 0.75 dollars.
func (f *fixture) recordPi() {
	f.t.Helper()
	line, err := json.Marshal(map[string]any{"type": "message", "message": map[string]any{
		"role": "assistant", "model": "claude-x", "responseId": "r1", "timestamp": now.Add(-time.Hour).UnixMilli(),
		"usage": map[string]any{"input": 1000, "output": 500, "cost": map[string]any{"total": 0.75}}}})
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(f.home, ".pi", "agent", "sessions", "p", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, append(line, '\n'), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) request(flags map[string]string, words ...string) Request {
	caps := ui.Caps{Width: 120}
	caps.JSON = f.json
	return Request{
		Words: words, Flags: flags, Settings: settings.Default(),
		Base: Config{
			Home: f.home, GOOS: "linux", CacheDir: f.cache, Client: f.client, Now: func() time.Time { return now },
			Has:      func(name string) bool { _, ok := f.env[name]; return ok },
			Env:      func(name string) string { return f.env[name] },
			LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		},
		Activity: fakeActivity{},
		Out:      ui.New(&f.out, caps), Progress: ui.New(&f.errOut, ui.Caps{Width: 120}),
	}
}

func (f *fixture) run(flags map[string]string, words ...string) (string, error) {
	f.t.Helper()
	f.out.Reset()
	err := Run(context.Background(), f.request(flags, words...))
	return f.out.String(), err
}

// setOption sets a setting for one request.
func setOption(r *Request, key, value string) {
	options := map[string]string{}
	for k, v := range r.Settings.Options {
		options[k] = v
	}
	options[key] = value
	r.Settings.Options = options
}

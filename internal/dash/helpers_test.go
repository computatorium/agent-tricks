package dash

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agenttricks/internal/notify"
	"agenttricks/internal/settings"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage/app"
)

// now is the fixed clock of every test: noon, local time.
var now = time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local)

// spyDevice records the first frame and how often it was closed.
type spyDevice struct {
	*tui.Fake
	closes atomic.Int32
	mu     sync.Mutex
	first  []string
}

func (d *spyDevice) Draw(b *tui.Buffer) error {
	d.mu.Lock()
	if d.first == nil {
		d.first = b.Lines()
	}
	d.mu.Unlock()
	return d.Fake.Draw(b)
}

func (d *spyDevice) Close() error {
	d.closes.Add(1)
	return d.Fake.Close()
}

type failTransport struct{ t *testing.T }

func (f failTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("unexpected request to %s", r.URL)
	return nil, os.ErrPermission
}

// harness runs the real loop on a fake terminal over a temp home with
// synthetic logs.
type harness struct {
	t        *testing.T
	dev      *spyDevice
	session  *app.Session
	done     chan error
	cancel   context.CancelFunc
	home     string
	config   string
	mu       sync.Mutex
	notified []notify.Message
	written  map[string]string
}

type setup struct {
	width, height int
	options       map[string]string
	write         func(ctx context.Context, key, value string) error
	skipLogs      bool
	model         string // the model of the first log; claude-x when empty
	ascii         bool
	beforeRefresh func(context.Context)
	logo          string
	tips          func(tips.Facts, int) []tips.Tip
	// accounts, when set, receives the temporary home and returns the ax
	// account fakes; nil reads the registry under the temporary config directory.
	accounts func(home string) (Accounts, app.Logins)
}

// writeLog adds one Pi request of the given cost to a session.
func writeLog(t *testing.T, home, file, session, project, model string, cost float64, at time.Time) {
	t.Helper()
	// A Pi header starts with its type, as the real files do; the parser
	// relies on that.
	id, _ := json.Marshal(session)
	cwd, _ := json.Marshal(project)
	var text strings.Builder
	text.WriteString(`{"type":"session","id":` + string(id) + `,"cwd":` + string(cwd) + "}\n")
	line, err := json.Marshal(map[string]any{"type": "message", "message": map[string]any{
		"role": "assistant", "model": model, "responseId": session + "-1", "timestamp": at.UnixMilli(),
		"usage": map[string]any{"input": 1000, "output": 500, "reasoning": 100, "cost": map[string]any{"total": cost}}}})
	if err != nil {
		t.Fatal(err)
	}
	text.Write(line)
	text.WriteByte('\n')
	path := filepath.Join(home, ".pi", "agent", "sessions", "p", file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, s setup) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{t: t, home: filepath.Join(dir, "home"), config: filepath.Join(dir, "config"), done: make(chan error, 1)}
	t.Setenv("AX_CACHE_DIR", filepath.Join(dir, "cache"))
	t.Setenv("AX_CONFIG_HOME", h.config)
	if !s.skipLogs {
		writeLog(t, h.home, "a.jsonl", "sess-a", "/work/alpha", cmp.Or(s.model, "claude-x"), 0.75, now.Add(-time.Hour))
		writeLog(t, h.home, "b.jsonl", "sess-b", "/work/beta", "gpt-y", 2.0, now.Add(-2*time.Hour))
	}
	cfg := settings.Default()
	cfg.Options = map[string]string{"dash.interval": "200ms"}
	for k, v := range s.options {
		cfg.Options[k] = v
	}
	var fakeAccounts Accounts
	var fakeLogins app.Logins
	if s.accounts != nil {
		fakeAccounts, fakeLogins = s.accounts(h.home)
	}
	session, err := app.Open(app.Config{
		Home: h.home, GOOS: "linux", CacheDir: filepath.Join(dir, "cache", "usage"), Now: func() time.Time { return now },
		Env:      func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Client:   &http.Client{Transport: failTransport{t}}, Offline: true, Logins: fakeLogins,
	}.WithSettings(cfg))
	if err != nil {
		t.Fatal(err)
	}
	h.session = session
	t.Cleanup(func() { session.Close() }) // the cache is not under test here
	width, height := max(s.width, 1), max(s.height, 1)
	if s.width == 0 {
		width, height = 120, 40
	}
	h.dev = &spyDevice{Fake: tui.NewFake(width, height)}
	if s.ascii {
		theme := tui.DefaultTheme()
		theme.Unicode = false
		h.dev.SetTheme(theme)
	}
	o := Options{
		Device: h.dev, Session: session, Settings: cfg, Now: func() time.Time { return now }, Project: dir, Accounts: fakeAccounts, Write: s.write, Logo: s.logo, beforeRefresh: s.beforeRefresh, tipsFor: s.tips,
		Notify: func(_ context.Context, m notify.Message) error {
			h.mu.Lock()
			h.notified = append(h.notified, m)
			h.mu.Unlock()
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	t.Cleanup(cancel)
	go func() { h.done <- Run(ctx, o) }()
	t.Cleanup(func() { h.dev.Send(tui.Ctrl('c')) })
	return h
}

func (h *harness) text() string { return strings.Join(h.dev.Lines(), "\n") }

// waitFor waits until the screen shows text.
func (h *harness) waitFor(text string) {
	h.t.Helper()
	h.waitUntil(func(screen string) bool { return strings.Contains(screen, text) }, "screen showing "+text)
}

func (h *harness) waitUntil(ok func(screen string) bool, what string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok(h.text()) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s; the screen is:\n%s", what, h.text())
}

func (h *harness) press(keys ...tui.Key) { h.dev.Send(keys...) }
func (h *harness) typeText(text string)  { h.dev.SendText(text) }

// quit presses q and returns what Run returned.
func (h *harness) quit() error {
	h.press(tui.Char('q'))
	select {
	case err := <-h.done:
		return err
	case <-time.After(5 * time.Second):
		h.t.Fatal("Run did not return after q")
		return nil
	}
}

// rowOf is the screen line containing text.
func (h *harness) lineWith(text string) string {
	for _, line := range h.dev.Lines() {
		if strings.Contains(line, text) {
			return line
		}
	}
	return ""
}

var enter = tui.Key{Code: tui.KeyEnter}

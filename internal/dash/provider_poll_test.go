package dash

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

type blockedProvider struct {
	entered chan struct{}
	exited  chan struct{}
	calls   atomic.Int32
}

func (p *blockedProvider) RoundTrip(req *http.Request) (*http.Response, error) {
	p.calls.Add(1)
	p.entered <- struct{}{}
	<-req.Context().Done()
	p.exited <- struct{}{}
	return nil, req.Context().Err()
}

func TestDashboardLocalUsageWhileProviderBlocked(t *testing.T) {
	options := webTestOptions(t).withDefaults()
	client := &blockedProvider{entered: make(chan struct{}, 4), exited: make(chan struct{}, 4)}
	cfg := options.Session.Config()
	cfg.Offline, cfg.Accounts = false, true
	cfg.Client = &http.Client{Transport: client}
	cfg.Env = func(name string) string {
		switch name {
		case "OPENROUTER_API_KEY", "OPENAI_API_KEY":
			return "test-fixture"
		}
		return ""
	}
	cfg.Has = func(name string) bool { return name == "OPENROUTER_API_KEY" || name == "OPENAI_API_KEY" }
	if err := options.Session.Reconfigure(cfg); err != nil {
		t.Fatal(err)
	}
	m, err := newModel(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.refreshLoop(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-client.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("provider request did not start")
	}

	waitForLocalUsage(t, m, 1)
	writeLog(t, cfg.Home, "b.jsonl", "sess-b", "/work/next", "gpt-z", 1, now.Add(-time.Minute))
	for range 30 {
		m.requestRefresh()
	}
	waitForLocalUsage(t, m, 2)
	if calls := client.calls.Load(); calls != 1 {
		t.Fatalf("local scans started %d concurrent provider calls", calls)
	}

	cfg.Offline = true
	m.reconf <- cfg
	select {
	case <-client.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("reconfiguration did not cancel the provider request")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !options.Session.Config().Offline && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !options.Session.Config().Offline {
		t.Fatal("offline session did not replace the old one")
	}
	waitForLocalUsage(t, m, 2)
	if calls := client.calls.Load(); calls != 1 {
		t.Fatalf("offline session queried provider: %d calls", calls)
	}
}

func waitForLocalUsage(t *testing.T, m *model, requests int) {
	t.Helper()
	start := time.Now()
	for time.Since(start) < 2*time.Second {
		if m.loaded.Load() {
			snap := m.o.Session.Snapshot(usage.Filter{Range: usage.RangeAll})
			if snap.Stats.Total.Requests == requests {
				if snap.Spend.Metered <= 0 || snap.Spend.Unknown != 0 {
					t.Fatalf("unresolved local billing while provider blocked: %+v", snap.Spend)
				}
				t.Logf("%d requests visible after %s", requests, time.Since(start))
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("local dashboard did not show %d requests while the provider was blocked", requests)
}

type immediateProvider struct{ calls atomic.Int32 }

func (p *immediateProvider) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls.Add(1)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"usage":1}}`)), Header: make(http.Header)}, nil
}

func TestManualProviderRefreshHonorsIntervalAndWakesWhenDue(t *testing.T) {
	options := webTestOptions(t).withDefaults()
	cfg := options.Session.Config()
	cfg.Offline, cfg.Accounts, cfg.Poll = false, true, time.Hour
	transport := &immediateProvider{}
	cfg.Client = &http.Client{Transport: transport}
	cfg.Env = func(key string) string {
		if key == "OPENROUTER_API_KEY" {
			return "test-fixture"
		}
		return ""
	}
	var elapsed atomic.Int64
	cfg.Now = func() time.Time { return now.Add(time.Duration(elapsed.Load())) }
	if err := options.Session.Reconfigure(cfg); err != nil {
		t.Fatal(err)
	}
	m, err := newModel(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	updates := make(chan struct{}, 4)
	m.onChange = func() { updates <- struct{}{} }
	stop := m.startProviderPolls(t.Context())
	defer stop()
	next := func() {
		t.Helper()
		select {
		case <-updates:
		case <-time.After(2 * time.Second):
			t.Fatal("provider worker did not publish new account readings")
		}
	}
	next()
	m.requestRefresh()
	select {
	case <-updates:
		t.Fatal("manual refresh bypassed provider poll floor")
	case <-time.After(25 * time.Millisecond):
	}
	if got := transport.calls.Load(); got != 1 {
		t.Fatalf("early refresh sent %d requests", got)
	}
	elapsed.Store(int64(time.Hour))
	m.requestRefresh()
	next()
	if got := transport.calls.Load(); got != 2 {
		t.Fatalf("due refresh sent %d requests", got)
	}
	snap := options.Session.Snapshot(usage.Filter{Range: usage.RangeAll})
	if len(snap.Accounts) != 1 || !snap.Accounts[0].Reading.Seen.Equal(now.Add(time.Hour)) {
		t.Fatalf("manual refresh did not update provider reading: %+v", snap.Accounts)
	}
}

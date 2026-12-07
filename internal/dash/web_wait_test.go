package dash

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func waitForWebRequest(t *testing.T, h *webHandler, ctx context.Context, path, preference string) <-chan *httptest.ResponseRecorder {
	t.Helper()
	first := webTestResponse(h, webTestRequest(h, "GET", path, ""))
	request := webTestRequest(h, "GET", path, "").WithContext(ctx)
	request.Header.Set("If-None-Match", first.Header().Get("ETag"))
	request.Header.Set("Prefer", preference)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- webTestResponse(h, request) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.changeMu.Lock()
		subscribed := h.change != nil
		h.changeMu.Unlock()
		if subscribed {
			return done
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("conditional request did not subscribe")
	return nil
}

func TestWebWaitChange(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		act  func(*testing.T, *model)
	}{
		{"initial scan", "/api/view", func(t *testing.T, m *model) { m.refreshOnce(t.Context()) }},
		{"posted activity", "/api/view", func(t *testing.T, m *model) {
			m.post(func(m *model) { m.setNote("activity adopted") })
		}},
		{"new local usage", "/api/view?screen=models", func(t *testing.T, m *model) {
			writeLog(t, m.o.Session.Config().Home, "new.jsonl", "sess-new", "/work/beta", "gpt-new", 1, now.Add(-time.Minute))
			m.refreshOnce(t.Context())
		}},
		{"external saved layout", "/api/view", func(t *testing.T, m *model) {
			if err := m.o.Write(t.Context(), LayoutSetting, "usage:compact"); err != nil {
				t.Fatal(err)
			}
			m.pollLayout(time.Now())
			m.wg.Wait()
		}},
		{"settings write", "/api/view?screen=settings", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := webTestHandler(t)
			if test.name == "initial scan" {
				h.m.loaded.Store(false)
			}
			done := waitForWebRequest(t, h, t.Context(), test.path, "wait=20")
			start := time.Now()
			if test.act != nil {
				test.act(t, h.m)
			} else {
				write := webTestRequest(h, "POST", "/api/settings", `{"name":"dash.tips","value":"1"}`)
				if result := webTestResponse(h, write); result.Code != 200 {
					t.Fatal(result.Body.String())
				}
			}
			select {
			case response := <-done:
				if response.Code != 200 || response.Header().Get("Preference-Applied") != "wait=20" {
					t.Fatalf("status %d, headers %v", response.Code, response.Header())
				}
				t.Logf("change delivered in %v", time.Since(start))
			case <-time.After(2 * time.Second):
				t.Fatal("change did not wake the browser")
			}
		})
	}
}

func TestWebWaitTimeoutAndCancellation(t *testing.T) {
	h := webTestHandler(t)
	path := "/api/view?screen=models"
	start := time.Now()
	done := waitForWebRequest(t, h, t.Context(), path, "wait=1")
	h.mu.Lock()
	cached := h.views["screen=models"]
	h.mu.Unlock()
	h.signalChange() // An unrelated wakeup must not terminate an unchanged request.
	response := <-done
	if response.Code != 304 || response.Body.Len() != 0 || time.Since(start) < time.Second {
		t.Fatalf("idle wait returned %d after %v", response.Code, time.Since(start))
	}
	if &cached.json[0] != &h.views["screen=models"].json[0] {
		t.Fatal("idle wait rebuilt the cached view")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done = waitForWebRequest(t, h, ctx, path, "wait=20")
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled request kept waiting")
	}
}

func TestWebWaitPreferences(t *testing.T) {
	for _, tc := range []struct {
		header, tag string
		want        time.Duration
	}{
		{"", "tag", 0}, {"wait=20", "", 0}, {"wait=oops", "tag", 0},
		{"wait=-1", "tag", 0}, {"return=minimal, wait=5", "tag", 5 * time.Second},
		{"wait=999", "tag", 20 * time.Second},
	} {
		r := httptest.NewRequest("GET", "/api/view", nil)
		r.Header.Set("Prefer", tc.header)
		r.Header.Set("If-None-Match", tc.tag)
		if got := webWait(r); got != tc.want {
			t.Errorf("%q %q: got %v, want %v", tc.header, tc.tag, got, tc.want)
		}
	}
}

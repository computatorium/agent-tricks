package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/dash"
	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	usageapp "agenttricks/internal/usage/app"
)

var dashFixtureFlags = []string{"--offline", "--no-cache", "--range", "all", "--model", "=gpt-5"}

func TestDashboardLayoutAcrossWebAndTerminal(t *testing.T) {
	call := testCLI(t)
	seedDashboardUsage(t)
	commandOutput(t, call, "config", "set", "dash.logo", "none", "--user")
	commandOutput(t, call, "config", "set", "dash.tips", "0", "--user")

	web := startDashboardWeb(t)
	term := startDashboardTerminal(t)
	widgets := func() string { return strings.Join(term.Lines(), "\n") }
	before := waitForDashboardText(t, widgets, "Spend", "Known charges", "Token usage", "Requests")
	if strings.Index(before, "Spend") > strings.Index(before, "Token usage") {
		t.Fatalf("unexpected initial widget order:\n%s", before)
	}
	initial := web.waitForView(t, func(v dashboardWebView) bool { return v.Ready })
	if !initial.has("spend") || !initial.has("usage") || !initial.Offline || initial.Range != "all" || initial.requests() != 1 {
		t.Fatalf("web overview did not render the filtered offline fixture: %+v", initial)
	}
	web.request(t, http.MethodPost, "/api/layout", `{"revision":"","layout":[{"id":"usage","size":"wide"},{"id":"spend","size":"compact","hidden":true}]}`)

	edited := web.view(t)
	if edited.has("spend") || !edited.has("usage") || len(edited.Layout) == 0 ||
		edited.Layout[0].ID != "usage" || edited.Layout[0].Size != "wide" {
		t.Fatalf("web overview did not apply the layout: %+v", edited)
	}
	waitForDashboardText(t, widgets, "Token usage", "!Known charges")
	plain := commandOutput(t, call, append([]string{"dash"}, dashFixtureFlags...)...)
	if !strings.Contains(plain, "Token usage") || strings.Contains(plain, "\nSpend\n") {
		t.Fatalf("plain overview did not apply the shared layout:\n%s", plain)
	}
	saved := commandOutput(t, call, "config", "get", "dash.layout")
	if !strings.Contains(saved, "usage:wide,!spend:compact") {
		t.Fatalf("ax config did not read the web layout: %s", saved)
	}

	// Change the shared layout from the running terminal and read it back over HTTP.
	term.SendText("w")
	waitForDashboardText(t, widgets, "Overview widgets", "wide  Token usage")
	term.SendText(" \r")
	waitForDashboardText(t, widgets, "!Overview widgets", "!Token usage")
	if saved := commandOutput(t, call, "config", "get", "dash.layout"); !strings.Contains(saved, "!usage:wide,!spend:compact") {
		t.Fatalf("ax config did not read the terminal edit: %s", saved)
	}
	updated := web.waitForView(t, func(v dashboardWebView) bool { return !v.has("usage") })
	if updated.has("usage") || updated.has("spend") || len(updated.Layout) == 0 || !updated.Layout[0].Hidden {
		t.Fatalf("web overview did not adopt the terminal layout: %s", updated.Layout)
	}
	web.request(t, http.MethodPost, "/api/settings", `{"name":"dash.tips","value":"1"}`)
	if tips := commandOutput(t, call, "config", "get", "dash.tips"); !strings.HasPrefix(tips, "dash.tips = 1\n") {
		t.Fatalf("ax config did not read the web settings edit: %s", tips)
	}
}

func TestDashboardJSONRetainsUsageDocument(t *testing.T) {
	call := testCLI(t)
	seedDashboardUsage(t)
	args := append([]string{"--json"}, dashFixtureFlags...)
	var docs [2]map[string]any
	for i, command := range []string{"dash", "usage"} {
		out := commandOutput(t, call, append([]string{command}, args...)...)
		if err := json.Unmarshal([]byte(out), &docs[i]); err != nil {
			t.Fatalf("%s did not return one usage document: %s (%v)", command, out, err)
		}
	}
	if !reflect.DeepEqual(docs[0], docs[1]) {
		t.Fatalf("dash and usage returned different JSON documents")
	}
	total, ok := docs[0]["total"].(map[string]any)
	if docs[0]["range"] != "all" || !ok || total["input"] != float64(123) || total["requests"] != float64(1) {
		t.Fatalf("fixture did not reach the filtered JSON dashboard: range=%v total=%v", docs[0]["range"], total)
	}
}

func seedDashboardUsage(t *testing.T) {
	t.Helper()
	for i, model := range []string{"gpt-5", "gpt-5-mini"} {
		data := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"fixture-%d"}}
{"type":"turn_context","payload":{"model":%q}}
{"timestamp":"2026-01-02T03:04:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":168},"last_token_usage":{"input_tokens":123,"output_tokens":45}}}}
`, i, model)
		writeTestFile(t, filepath.Join(os.Getenv("CODEX_HOME"), "sessions", fmt.Sprintf("rollout-%d.jsonl", i)), data)
	}
}

type dashboardWebFixture struct {
	ctx    context.Context
	client *http.Client
	origin string
	token  string
}

type dashboardStartup chan string

func (w dashboardStartup) Write(p []byte) (int, error) {
	w <- string(p)
	return len(p), nil
}

func startDashboardWeb(t *testing.T) dashboardWebFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	announcement := make(dashboardStartup, 2)
	done := make(chan error, 1)
	var logs bytes.Buffer
	go func() {
		args := append([]string{"dash", "web", "--json"}, dashFixtureFlags...)
		done <- runCLI(ctx, args, announcement, &logs)
	}()
	select {
	case raw := <-announcement:
		t.Cleanup(func() { stopDashboard(t, cancel, done) })
		var output struct{ URL string }
		if err := json.Unmarshal([]byte(raw), &output); err != nil {
			t.Fatalf("expected a JSON browser URL, got %q: %v", raw, err)
		}
		address, err := url.Parse(output.URL)
		if err != nil || address.Scheme != "http" || address.Hostname() != "127.0.0.1" || address.Port() == "" || address.Fragment == "" {
			t.Fatalf("invalid loopback browser URL %q: %v", output.URL, err)
		}
		transport := &http.Transport{}
		t.Cleanup(transport.CloseIdleConnections)
		return dashboardWebFixture{
			ctx: ctx, client: &http.Client{Transport: transport, Timeout: 2 * time.Second},
			origin: address.Scheme + "://" + address.Host, token: address.Fragment,
		}
	case err := <-done:
		cancel()
		t.Fatalf("web dashboard exited before opening: %v\n%s", err, &logs)
	case <-time.After(5 * time.Second):
		stopDashboard(t, cancel, done)
		t.Fatal("web dashboard did not announce a browser URL")
	}
	return dashboardWebFixture{}
}

func startDashboardTerminal(t *testing.T) *tui.Fake {
	t.Helper()
	project, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := settings.LoadFor(project, "", "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	flags := map[string]string{"range": "all", "model": "=gpt-5", "offline": "", "no-cache": ""}
	req := usageapp.Request{Settings: cfg, Flags: flags}
	filter, err := usageapp.BuildFilter(cfg, flags)
	if err != nil {
		t.Fatal(err)
	}
	session, err := req.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	term := tui.NewFake(120, 45)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- dash.Run(ctx, dash.Options{
			Device: term, Session: session, Settings: cfg, Filter: filter, Project: project, Host: "codex",
		})
	}()
	t.Cleanup(func() { stopDashboard(t, cancel, done) })
	return term
}

func stopDashboard(t *testing.T, cancel context.CancelFunc, done <-chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("dashboard did not stop after cancellation")
	}
}

func (w dashboardWebFixture) request(t *testing.T, method, path, body string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(w.ctx, method, w.origin+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Ax-CSRF", w.token)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", w.origin)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s returned %s: %s (%v)", method, path, resp.Status, data, err)
	}
	return data
}

type dashboardWebView struct {
	Widgets []dash.Widget
	Layout  dash.Layout
	Ready   bool
	Offline bool
	Range   string
}

func (v dashboardWebView) has(widget string) bool {
	for _, w := range v.Widgets {
		if string(w.Spec.ID) == widget {
			return true
		}
	}
	return false
}

func (v dashboardWebView) requests() float64 {
	for _, widget := range v.Widgets {
		if widget.Spec.ID == "usage" {
			for _, metric := range widget.Data.Metrics {
				if metric.Label == "Requests" {
					return metric.Value
				}
			}
		}
	}
	return -1
}

func (w dashboardWebFixture) waitForView(t *testing.T, ready func(dashboardWebView) bool) dashboardWebView {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		v := w.view(t)
		if ready(v) {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("web dashboard did not adopt expected state: ready=%t, layout=%s", v.Ready, v.Layout)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (w dashboardWebFixture) view(t *testing.T) dashboardWebView {
	t.Helper()
	var v dashboardWebView
	raw := w.request(t, http.MethodGet, "/api/view", "")
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode browser overview: %s (%v)", raw, err)
	}
	return v
}

func waitForDashboardText(t *testing.T, screen func() string, want ...string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		text := screen()
		matched := true
		for _, token := range want {
			value, absent := strings.CutPrefix(token, "!")
			matched = matched && strings.Contains(text, value) != absent
		}
		if matched {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("terminal did not show expected widgets %v:\n%s", want, text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

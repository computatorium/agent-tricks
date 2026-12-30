package dash

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/login"
	"agenttricks/internal/settings"
	"agenttricks/internal/tips"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

func webTestOptions(t *testing.T) Options {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("AX_STATE_DIR", filepath.Join(dir, "state"))
	home := filepath.Join(dir, "home")
	writeLog(t, home, "a.jsonl", "sess-a", "/work/alpha", "gpt-y", 1.0, now.Add(-time.Hour))
	cfg := settings.Default()
	session, err := app.Open(app.Config{
		Home: home, GOOS: "linux", Offline: true, Now: func() time.Time { return now },
		Env: func(string) string { return "" }, LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Client: &http.Client{Transport: failTransport{t}},
	}.WithSettings(cfg))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	return Options{Session: session, Settings: cfg, Accounts: noAccounts{}, Project: dir,
		Now: func() time.Time { return now }, Filter: usage.Filter{Range: usage.RangeAll}}
}

func TestWebTipsKeepRunDescriptionsOutOfTheHeadline(t *testing.T) {
	task := strings.Repeat("Review the project. ", 50) + "Check the last file."
	m := testModel(t, 120, 40, true)
	m.work.Runs = []activity.Run{{Task: task, Next: "ax resume newest", Updated: now}}
	for _, summary := range []string{"1 unfinished run", "2 unfinished runs"} {
		found := false
		for _, tip := range m.webTips() {
			if tip.ID == string(tips.RunUnfinished) {
				found = true
				if tip.Text != summary || tip.Detail != task || tip.Command != "ax resume newest" {
					t.Errorf("run tip = %#v, want summary %q with original task and command", tip, summary)
				}
			}
		}
		if !found {
			t.Fatalf("missing run tip for %q", summary)
		}
		m.work.Runs = append(m.work.Runs, activity.Run{Task: "Earlier", Next: "ax resume older", Updated: now.Add(-time.Hour)})
	}
}

func webTestHandler(t *testing.T) *webHandler {
	t.Helper()
	m, err := newModel(t.Context(), webTestOptions(t).withDefaults())
	if err != nil {
		t.Fatal(err)
	}
	m.refreshOnce(t.Context())
	h, err := newWebHandler(m, "127.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func webTestRequest(h *webHandler, method, path, body string) *http.Request {
	r := httptest.NewRequest(method, h.origin+path, strings.NewReader(body))
	r.Header.Set("X-Ax-CSRF", h.token)
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", h.origin)
	}
	return r
}

func webTestResponse(h *webHandler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebRequestsRequireLoopbackAndCapability(t *testing.T) {
	h := webTestHandler(t)
	tests := []struct {
		name, method, path string
		alter              func(*http.Request)
	}{
		{"foreign host", "GET", "/api/view", func(r *http.Request) { r.Host = "rebound.test" }},
		{"missing capability", "GET", "/api/view", func(r *http.Request) { r.Header.Del("X-Ax-CSRF") }},
		{"invalid capability", "POST", "/api/refresh", func(r *http.Request) { r.Header.Set("X-Ax-CSRF", "wrong") }},
		{"wrong origin", "POST", "/api/refresh", func(r *http.Request) { r.Header.Set("Origin", "http://other.test") }},
		{"missing origin", "POST", "/api/refresh", func(r *http.Request) { r.Header.Del("Origin") }},
		{"cross site", "GET", "/api/view", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := webTestRequest(h, test.method, test.path, "{}")
			test.alter(r)
			if w := webTestResponse(h, r); w.Code != http.StatusForbidden {
				t.Fatalf("response %d: %s", w.Code, w.Body.String())
			}
		})
	}
	if len(h.m.kick) != 0 {
		t.Fatal("a refused refresh reached the usage session")
	}
}

func TestWebViewFiltersAndReusesUnchangedResponses(t *testing.T) {
	h := webTestHandler(t)
	path := "/api/view?screen=models&filter=7d+model:gpt-y"
	first := webTestResponse(h, webTestRequest(h, "GET", path, ""))
	var view webView
	if err := json.Unmarshal(first.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if first.Code != http.StatusOK || !view.Offline || !view.Ready || view.Range != usage.Range7d ||
		view.Table == nil || len(view.Table.Rows) != 1 {
		t.Fatalf("view status %d: %+v", first.Code, view)
	}
	r := webTestRequest(h, "GET", path, "")
	r.Header.Set("If-None-Match", first.Header().Get("ETag"))
	if w := webTestResponse(h, r); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("conditional GET status %d: %s", w.Code, w.Body.String())
	}
	row := view.Table.Rows[0]
	query := url.Values{"screen": {"models"}, "filter": {view.Filter},
		"dimension": {string(row.Dimension)}, "value": {row.Value}}
	w := webTestResponse(h, webTestRequest(h, "GET", "/api/view?"+query.Encode(), ""))
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.Detail == nil || view.Detail.Filter == "" {
		t.Fatalf("drilldown status %d: %s (%v)", w.Code, w.Body.String(), err)
	}
	if invalid := webTestResponse(h, webTestRequest(h, "GET", "/api/view?range=bad", "")); invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid range status %d: %s", invalid.Code, invalid.Body.String())
	}
}

func TestWebSettingsValidationAndAdaptiveReset(t *testing.T) {
	h := webTestHandler(t)
	cases := []struct {
		path, body string
		status     int
	}{
		{"settings", `{"name":"usage.keys","value":"openai=OTHER_TOKEN"}`, http.StatusBadRequest},
		{"settings", `{"name":"dash.tips","value":"-1"}`, http.StatusBadRequest},
		{"settings", `{"name":"usage.accounts","value":"on"}`, http.StatusOK},
		{"settings", `{"name":"dash.layout","value":""}`, http.StatusBadRequest},
		{"layout", `{"layout":[]}`, http.StatusBadRequest},
	}
	for _, test := range cases {
		r := webTestRequest(h, "POST", "/api/"+test.path, test.body)
		if w := webTestResponse(h, r); w.Code != test.status {
			t.Errorf("POST %s status %d: %s", test.path, w.Code, w.Body.String())
		}
	}
	select {
	case config := <-h.m.reconf:
		if !config.Offline {
			t.Fatal("settings edit removed offline mode")
		}
	default:
		t.Fatal("settings edit did not reconfigure usage")
	}
}

func TestWebLayoutRejectsStaleDraft(t *testing.T) {
	h := webTestHandler(t)
	entries := Layout{{ID: "usage", Size: WidgetWide, Hidden: true}}
	save := func(revision string, layout Layout) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(webLayoutEdit{Layout: &layout, Revision: &revision})
		if err != nil {
			t.Fatal(err)
		}
		return webTestResponse(h, webTestRequest(h, "POST", "/api/layout", string(body)))
	}
	w := save("", entries)
	if w.Code != http.StatusOK {
		t.Fatalf("first layout save status %d: %s", w.Code, w.Body.String())
	}
	w = save("", Layout{})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale layout save status %d: %s", w.Code, w.Body.String())
	}
	w = webTestResponse(h, webTestRequest(h, "GET", "/api/view", ""))
	var view webView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.LayoutRevision == "" || len(view.Layout) == 0 ||
		view.Layout[0] != entries[0] {
		t.Fatalf("conflict lost the saved layout: %s (%v)", w.Body.String(), err)
	}
	w = save(view.LayoutRevision, Layout{})
	if w.Code != http.StatusOK || h.m.cfg.Option(LayoutSetting) != "" {
		t.Fatalf("adaptive reset status %d: %s", w.Code, w.Body.String())
	}
}

func TestWebCancellationWaitsForRefresh(t *testing.T) {
	o := webTestOptions(t)
	refreshing := make(chan struct{})
	o.beforeRefresh = func(ctx context.Context) {
		close(refreshing)
		<-ctx.Done()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	announced := make(chan string, 1)
	go func() {
		done <- RunWeb(ctx, o, func(address string) { announced <- address })
	}()
	select {
	case address := <-announced:
		u, err := url.Parse(address)
		if err != nil || u.Hostname() != "127.0.0.1" || len(u.Fragment) < 20 {
			t.Fatalf("server announced an invalid session URL: %q", address)
		}
	case err := <-done:
		t.Fatalf("server stopped before binding: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not bind")
	}
	select {
	case <-refreshing:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start refreshing")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop on cancellation")
	}
}

func TestWebSwitchesAccountForNewLaunches(t *testing.T) {
	h := webTestHandler(t)
	accounts := &fakeAccounts{current: "default"}
	h.m.o.Accounts = accounts
	h.m.readLogins()
	account := "login:claude/work"
	query := url.Values{"screen": {"accounts"}, "dimension": {"account"}, "value": {account}}
	w := webTestResponse(h, webTestRequest(h, "GET", "/api/view?"+query.Encode(), ""))
	var view webView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.Detail == nil || view.Detail.AccountAction != "work" {
		t.Fatalf("detail does not offer the managed account: %s (%v)", w.Body.String(), err)
	}

	// A second tab can update the shared display snapshot before the
	// first tab submits the action from its open account detail.
	w = webTestResponse(h, webTestRequest(h, "GET", "/api/view?screen=accounts&filter=account:another", ""))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), account) {
		t.Fatalf("other tab did not exclude the managed account: %s", w.Body.String())
	}
	payload, err := json.Marshal(map[string]string{"value": account, "id": view.Detail.AccountID})
	if err != nil {
		t.Fatal(err)
	}
	w = webTestResponse(h, webTestRequest(h, "POST", "/api/accounts", string(payload)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "new launches use work") {
		t.Fatalf("account switch status %d: %s", w.Code, w.Body.String())
	}
	if got := accounts.calls(); !slices.Equal(got, []string{"claude/work/global"}) {
		t.Fatalf("account use calls = %v", got)
	}
}

func TestWebDismissesTipUsingSharedSetting(t *testing.T) {
	h := webTestHandler(t)
	id := string(tips.Catalog()[0].ID)
	w := webTestResponse(h, webTestRequest(h, "POST", "/api/tips", `{"id":"`+id+`"}`))
	if w.Code != http.StatusOK || !slices.Contains(h.m.cfg.OptionList("usage.tips.hidden"), id) {
		t.Fatalf("dismiss tip status %d: %s", w.Code, w.Body.String())
	}
}

type webSlotAccounts struct {
	fakeAccounts
}

func (*webSlotAccounts) Status(string) ([]login.HarnessStatus, error) { return slotOnlyLogins(), nil }

func TestWebRejectsMachineLoginSwitches(t *testing.T) {
	for _, offline := range []bool{false, true} {
		h := webTestHandler(t)
		config := h.m.o.Session.Config()
		config.Offline = offline
		if err := h.m.o.Session.Reconfigure(config); err != nil {
			t.Fatal(err)
		}
		accounts := &webSlotAccounts{}
		h.m.o.Accounts = accounts
		h.m.snap = h.m.o.Session.Snapshot(usage.Filter{})
		h.m.logins = slotOnlyLogins()
		account := "login:agy/work"
		detail := h.m.webDetail(h.m.activeFilter(), drill{usage.DimAccount, account})
		if detail.AccountAction != "" {
			t.Errorf("offline=%v detail offers a machine-wide switch: %+v", offline, detail)
		}
		w := webTestResponse(h, webTestRequest(h, "POST", "/api/accounts", `{"value":"login:agy/work"}`))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "one login per computer") || len(accounts.calls()) > 0 {
			t.Errorf("offline=%v switch status %d: %s, calls = %v", offline, w.Code, w.Body.String(), accounts.calls())
		}
	}
}

func TestWebFilterPeriodOverridesDropdownAndIncludesOlderUsage(t *testing.T) {
	o := webTestOptions(t)
	writeLog(t, filepath.Join(o.Project, "home"), "older.jsonl", "older-session", "/work/older", "gpt", 2, now.AddDate(0, 0, -14))
	o.Filter = usage.Filter{Range: usage.RangeToday}
	m, err := newModel(t.Context(), o.withDefaults())
	if err != nil {
		t.Fatal(err)
	}
	m.refreshOnce(t.Context())
	h, err := newWebHandler(m, "127.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter string
		rng    usage.Range
		rows   int
	}{{"model:gpt", usage.RangeToday, 1}, {"30d model:gpt", usage.Range30d, 2}} {
		query := url.Values{"screen": {"models"}, "range": {"today"}, "filter": {tc.filter}}
		resp := webTestResponse(h, webTestRequest(h, "GET", "/api/view?"+query.Encode(), ""))
		var view webView
		if err := json.Unmarshal(resp.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if resp.Code != 200 || view.Range != tc.rng || view.Table == nil || len(view.Table.Rows) != tc.rows {
			t.Fatalf("%s: HTTP %d range %s table %+v", tc.filter, resp.Code, view.Range, view.Table)
		}
		older := slices.ContainsFunc(view.Table.Rows, func(row webRow) bool { return row.Value == "gpt" })
		if older != (tc.rng == usage.Range30d) {
			t.Fatal(view.Table.Rows)
		}
	}
}

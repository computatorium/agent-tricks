package usage_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/account"
	"agenttricks/internal/usage/logs"
)

// engineOver builds an engine over Claude Code log fixtures in a temporary
// home, with the account layer offline and the environment injected.
func engineOver(t *testing.T, config string, env map[string]string) *usage.Engine {
	t.Helper()
	home := t.TempDir()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.Local)
	project := filepath.Join(home, ".claude", "projects", "p")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"` + now.Add(-30*time.Minute).Format(time.RFC3339) +
		`","sessionId":"s1","message":{"id":"m1","model":"claude-sonnet-4-5","usage":{"input_tokens":1000000,"output_tokens":100000}}}` + "\n"
	if err := os.WriteFile(filepath.Join(project, "s1.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	getenv := func(name string) string { return env[name] }
	store, err := logs.Open(logs.Options{Home: home, GOOS: "linux", Env: getenv, Harnesses: []string{"claude"}})
	if err != nil {
		t.Fatal(err)
	}
	tracker := account.NewTracker(account.Options{Home: home, Env: getenv, GOOS: "linux", Offline: true, CacheDir: t.TempDir(),
		Now: func() time.Time { return now }})
	pricer, err := usage.DefaultPricer(now, 10*365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	engine := usage.NewEngine(usage.EngineOptions{Events: store, Accounts: tracker, Pricer: pricer, Offline: true,
		Budgets: usage.BudgetConfig{Limits: map[usage.BudgetPeriod]float64{usage.BudgetDaily: 1}, WarnPercent: 50, Basis: usage.BudgetPaid},
		Now:     func() time.Time { return now }})
	if _, err := engine.Refresh(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return engine
}

// Spend of a session on an API key is money paid, and fires a budget
// alert on the default paid basis; spend of a subscription session is not.
func TestPaidSpendFromLogFixtures(t *testing.T) {
	filter, err := usage.ParseFilter("30d")
	if err != nil {
		t.Fatal(err)
	}
	apiKey := engineOver(t, "", map[string]string{"ANTHROPIC_API_KEY": "set"})
	if paid := apiKey.Snapshot(filter).Spend.Paid(); paid <= 0 {
		t.Errorf("an API-key session paid %v, want more than 0", paid)
	}
	if alerts := apiKey.Alerts(); len(alerts) == 0 {
		t.Error("no budget alert fired for the API-key session")
	}
	plan := engineOver(t, `{"oauthAccount":{"emailAddress":"a@example.test"}}`, nil)
	snap := plan.Snapshot(filter)
	if snap.Spend.Paid() != 0 || snap.Spend.SubscriptionValue <= 0 {
		t.Errorf("a subscription session: paid %v, value %v", snap.Spend.Paid(), snap.Spend.SubscriptionValue)
	}
	if alerts := plan.Alerts(); len(alerts) != 0 {
		t.Errorf("a subscription session raised %+v", alerts)
	}
}

func TestOrganizationBillsAndUnattributedLog(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	dir := filepath.Join(home, ".pi", "agent", "sessions", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"usage","provider":"openai","model":"fixture","timestamp":%d,"usage":{"input":1,"cost":30}}`+"\n", now.Add(-time.Minute).UnixMilli())
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"OPENAI_API_KEY": "fixture-user-key", "OPENAI_ADMIN_KEY": "fixture-admin-a", "ORG_B_ADMIN": "fixture-admin-b"}
	getenv := func(name string) string { return env[name] }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		amount := 50
		switch r.Header.Get("Authorization") {
		case "Bearer fixture-admin-a":
		case "Bearer fixture-admin-b":
			amount = 10
		default:
			t.Error("unexpected key or endpoint")
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `{"data":[{"start_time":%d,"end_time":%d,"results":[{"amount":{"value":%d,"currency":"usd"}}]}]}`, now.Add(-time.Hour).Unix(), now.Unix(), amount)
	}))
	defer srv.Close()
	store, err := logs.Open(logs.Options{Home: home, GOOS: "linux", Env: getenv, Harnesses: []string{"pi"}})
	if err != nil {
		t.Fatal(err)
	}
	tracker := account.NewTracker(account.Options{Home: home, GOOS: "linux", Env: getenv, Enabled: true, Now: func() time.Time { return now }, BaseURL: map[string]string{"openai": srv.URL}, ExtraKeys: map[string][]string{"openai": {"ORG_B_ADMIN"}}})
	engine := usage.NewEngine(usage.EngineOptions{Events: store, Accounts: tracker, Pricer: usage.NewPricer(nil, now, time.Hour), Now: func() time.Time { return now }})
	if _, err := engine.Refresh(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	got := engine.Snapshot(usage.Filter{}).Spend
	if got.Paid() != 60 || got.Reported != 60 || got.MeteredUnattributed != 30 {
		t.Fatalf("spend %+v paid %v", got, got.Paid())
	}
}

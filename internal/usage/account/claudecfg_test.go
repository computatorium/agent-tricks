package account

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func decode(t *testing.T, text string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestClaudeTier(t *testing.T) {
	tests := []struct {
		name, account, key, shown string
	}{
		{"pro", `{"organizationType":"claude_pro"}`, "pro", "pro"},
		{"max", `{"organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_5x"}`, "max", "max"},
		{"ultra by name", `{"organizationType":"claude_ultra"}`, "ultra", "ultra"},
		{"ultra by 20x tier", `{"organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_20x"}`, "ultra", "max"},
		{"team", `{"organizationType":"claude_team"}`, "", "team"},
		{"plain pro", `{"organizationType":"pro"}`, "pro", "pro"},
		{"empty", `{}`, "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			key, shown := ClaudeTier(decode(t, test.account))
			if key != test.key || shown != test.shown {
				t.Errorf("claudeTier = %q, %q; want %q, %q", key, shown, test.key, test.shown)
			}
		})
	}
	if key, shown := ClaudeTier(nil); key != "" || shown != "" {
		t.Errorf("ClaudeTier(nil) = %q, %q", key, shown)
	}
}

func TestClaudeWindows(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want []usage.Window
	}{
		{"limits list", `{"limits":[{"kind":"session","percent":25,"resets_at":"2026-11-18T15:00:00Z"},
			{"kind":"weekly_all","percent":50},{"kind":"weekly_model","percent":10,"scope":{"model":{"display_name":"Opus"}}},
			{"kind":"extra_thing","percent":5},{"percent":"bad"},{"kind":"session"}]}`,
			[]usage.Window{
				{Label: usage.LabelFiveHour, Minutes: 300, Used: 0.25, Resets: time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC)},
				{Label: usage.LabelWeekly, Minutes: 10080, Used: 0.5},
				{Label: "Opus", Minutes: 10080, Used: 0.1},
				{Label: "extra thing", Minutes: 10080, Used: 0.05},
			}},
		{"older shape", `{"five_hour":{"utilization":10,"resets_at":1700000000},"seven_day":{"utilization":20},
			"seven_day_opus":{"utilization":30},"seven_day_sonnet":{"utilization":40},"seven_day_oauth_apps":null}`,
			[]usage.Window{
				{Label: usage.LabelFiveHour, Minutes: 300, Used: 0.1, Resets: time.Unix(1700000000, 0)},
				{Label: usage.LabelWeekly, Minutes: 10080, Used: 0.2},
				{Label: "Opus", Minutes: 10080, Used: 0.3},
				{Label: "Sonnet", Minutes: 10080, Used: 0.4},
			}},
		{"promo allowance", `{"limits":[],"five_hour":{"utilization":1},"promo_bonus":{"utilization":50,"resets_at":1700000000},"promo_idle":{"utilization":5}}`,
			[]usage.Window{
				{Label: usage.LabelFiveHour, Minutes: 300, Used: 0.01},
				{Label: "promo", Used: 0.5, Resets: time.Unix(1700000000, 0)},
			}},
		{"nothing", `{}`, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := claudeWindows(decode(t, test.doc))
			if len(got) != len(test.want) {
				t.Fatalf("windows = %+v, want %+v", got, test.want)
			}
			for i := range got {
				if got[i].Label != test.want[i].Label || got[i].Minutes != test.want[i].Minutes ||
					fmt.Sprintf("%.4f", got[i].Used) != fmt.Sprintf("%.4f", test.want[i].Used) || !got[i].Resets.Equal(test.want[i].Resets) {
					t.Errorf("window %d = %+v, want %+v", i, got[i], test.want[i])
				}
			}
		})
	}
}

func TestMoney(t *testing.T) {
	tests := []struct {
		name   string
		value  any
		places float64
		want   float64
		ok     bool
	}{
		{"object", map[string]any{"amount_minor": 2000.0, "exponent": 2.0}, 2, 20, true},
		{"object exponent wins", map[string]any{"amount_minor": 5000.0, "exponent": 3.0}, 2, 5, true},
		{"object without exponent", map[string]any{"amount_minor": 1234.0}, 2, 12.34, true},
		{"bare minor units", 1500.0, 2, 15, true},
		{"places from caller", 1500.0, 0, 1500, true},
		{"too many places", 1.0, 7, 0, false},
		{"negative places", 1.0, -1, 0, false},
		{"string", "12", 2, 0, false},
		{"missing", nil, 2, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := money(test.value, test.places)
			if ok != test.ok || (ok && fmt.Sprintf("%.4f", got) != fmt.Sprintf("%.4f", test.want)) {
				t.Errorf("money = %v, %v; want %v, %v", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestClaudeCredits(t *testing.T) {
	tests := []struct {
		name  string
		doc   string
		spend *usage.Credit // the usage credit; nil when none
		promo usage.Credit
	}{
		{"spend object", `{"spend":{"enabled":true,"used":{"amount_minor":1250,"exponent":2},"limit":{"amount_minor":5000},"balance":3750,"disabled_reason":"over_limit"},"promo_credits":{}}`,
			&usage.Credit{Kind: usage.CreditUsage, Unit: "USD", Enabled: true, HasEnabled: true, Used: 12.5, HasUsed: true, Limit: 50, HasLimit: true, Balance: 37.5, HasBalance: true, Note: "over limit"},
			usage.Credit{Kind: usage.CreditPromo, Unit: "USD", Note: "amount not readable"}},
		{"extra usage in credits", `{"extra_usage":{"is_enabled":false,"used_credits":1000,"monthly_limit":2000,"decimal_places":2,"disabled_reason":"org_level_disabled"}}`,
			&usage.Credit{Kind: usage.CreditUsage, Unit: "USD", HasEnabled: true, Used: 10, HasUsed: true, Limit: 20, HasLimit: true, Note: "org level disabled"},
			usage.Credit{Kind: usage.CreditPromo, Unit: "USD", Note: "not reported"}},
		{"promo present but null", `{"promo_credits":null}`, nil,
			usage.Credit{Kind: usage.CreditPromo, Unit: "USD", HasBalance: true, Note: "none"}},
		{"promo remaining dollars", `{"promo_credits":{"remaining_dollars":7.5,"limit_dollars":10}}`, nil,
			usage.Credit{Kind: usage.CreditPromo, Unit: "USD", Balance: 7.5, HasBalance: true, Limit: 10, HasLimit: true}},
		{"promo balance from limit and used", `{"promo_credits":{"limit":{"amount_minor":1000},"used":{"amount_minor":250}}}`, nil,
			usage.Credit{Kind: usage.CreditPromo, Unit: "USD", Balance: 7.5, HasBalance: true, Limit: 10, HasLimit: true, Used: 2.5, HasUsed: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := claudeCredits(decode(t, test.doc))
			want := []usage.Credit{test.promo}
			if test.spend != nil {
				want = []usage.Credit{*test.spend, test.promo}
			}
			if len(got) != len(want) {
				t.Fatalf("credits = %+v", got)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Errorf("credit %d = %+v, want %+v", i, got[i], want[i])
				}
			}
		})
	}
}

func TestClaudeCachedUsageOffline(t *testing.T) {
	h := newHarness(t)
	h.opts.Offline = true
	h.write(".claude/settings.json", `{}`)
	fetchedAt := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	h.write(".claude.json", fmt.Sprintf(`{"oauthAccount":{"emailAddress":"me@example.test","organizationType":"claude_max"},
		"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{"limits":[{"kind":"session","percent":40,"resets_at":"2026-11-18T14:00:00Z"}]}}}`, fetchedAt.UnixMilli()))
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	account := find(t, tracker.Accounts(), "anthropic/claude")
	reading := account.Reading
	if reading.State != usage.ReadingLocal || !reading.Seen.Equal(fetchedAt) || len(reading.Windows) != 1 || reading.Windows[0].Used != 0.4 {
		t.Fatalf("reading = %+v", reading)
	}
	if account.Plan != "max" {
		t.Errorf("plan = %q", account.Plan)
	}
	history := tracker.History()
	if len(history) != 1 || history[0].UsedPercent != 40 || history[0].Plan != "max" || !history[0].Time.Equal(fetchedAt) {
		t.Errorf("history = %+v", history)
	}
	// A window whose reset time passed shows as unused.
	h.opts.Now = func() time.Time { return time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC) }
	if used := find(t, h.tracker().Accounts(), "anthropic/claude").Reading.Windows[0].Used; used != 0 {
		t.Errorf("used after reset = %v", used)
	}
}

func TestClaudeCachedUsageIsReReadWhenFileChanges(t *testing.T) {
	h := newHarness(t)
	h.opts.Offline = true
	h.write(".claude/settings.json", `{}`)
	write := func(percent int) {
		h.write(".claude.json", fmt.Sprintf(`{"oauthAccount":{},"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{"five_hour":{"utilization":%d}}}}`, 1_700_000_000_000+percent, percent))
	}
	write(10)
	tracker := h.tracker()
	if used := find(t, tracker.Accounts(), "anthropic/claude").Reading.Windows[0].Used; used != 0.1 {
		t.Fatalf("used = %v", used)
	}
	write(55)
	// A filesystem can timestamp both same-length writes in the same tick.
	path := filepath.Join(h.home, ".claude.json")
	stamp := time.Unix(1_700_000_055, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if used := find(t, tracker.Accounts(), "anthropic/claude").Reading.Windows[0].Used; used != 0.55 {
		t.Errorf("used after change = %v", used)
	}
	if err := os.Remove(filepath.Join(h.home, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	if state := find(t, tracker.Accounts(), "anthropic/claude").Reading.State; state != usage.ReadingOffline {
		t.Errorf("state without the file = %q", state)
	}
}

func TestClaudeConfigInsideCustomDirectory(t *testing.T) {
	h := newHarness(t)
	h.opts.Offline = true
	dir := filepath.Join(h.home, "custom")
	h.write("custom/.claude.json", `{"oauthAccount":{"emailAddress":"c@example.test"},"cachedUsageUtilization":{"fetchedAtMs":1700000000000,"utilization":{"five_hour":{"utilization":1}}}}`)
	h.env["CLAUDE_CONFIG_DIR"] = dir
	h.write(".claude.json", `{"oauthAccount":{"emailAddress":"home@example.test"}}`)
	accounts := h.tracker().Accounts()
	if len(accounts) != 1 || accounts[0].Label != "c@example.test" || accounts[0].Reading.State != usage.ReadingLocal {
		t.Errorf("accounts = %+v", accounts)
	}
}

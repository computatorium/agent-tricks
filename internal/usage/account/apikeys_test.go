package account

import (
	"context"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

func TestKeyQueriesMatchRegistry(t *testing.T) {
	for _, info := range provider.All() {
		_, has := keyQueries[info.ID]
		if has == info.LogsOnly() {
			t.Errorf("%s: registry logs-only = %v but query implemented = %v", info.ID, info.LogsOnly(), has)
		}
	}
	for id := range keyQueries {
		if _, ok := provider.Lookup(id); !ok {
			t.Errorf("query for unknown provider %q", id)
		}
	}
}

func TestAPIKeyQueries(t *testing.T) {
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		provider string
		env      string
		key      string
		path     string
		header   string // the header that carries the key; "" means Authorization: Bearer
		wantArgs map[string]string
		response string
		check    func(t *testing.T, r usage.Reading)
	}{
		{
			name: "anthropic cost report in cents", provider: "anthropic", env: "ANTHROPIC_ADMIN_KEY", key: "sk-ant-admin-" + secret, header: "x-api-key",
			path: "/v1/organizations/cost_report", wantArgs: map[string]string{"starting_at": "2026-11-01T00:00:00Z", "bucket_width": "1d"},
			response: `{"data":[{"starting_at":"2026-11-17T00:00:00Z","ending_at":"2026-11-18T00:00:00Z","results":[
				{"amount":"123.5","currency":"USD"},{"amount":"76.5","currency":"USD"}]},
				{"starting_at":"2026-11-18T00:00:00Z","ending_at":"2026-11-19T00:00:00Z","results":[]}],"has_more":true}`,
			check: func(t *testing.T, r usage.Reading) {
				if len(r.Costs) != 1 || r.Costs[0].Amount != 2 || r.Costs[0].Currency != "USD" ||
					r.Costs[0].Start.Day() != 17 || len(r.Notes) != 1 {
					t.Errorf("costs %+v notes %v", r.Costs, r.Notes)
				}
			},
		},
		{
			name: "openai costs", provider: "openai", env: "OPENAI_ADMIN_KEY", key: "sk-admin-" + secret,
			path: "/v1/organization/costs", wantArgs: map[string]string{"start_time": "1793491200", "bucket_width": "1d"},
			response: `{"object":"page","data":[{"object":"bucket","start_time":1794787200,"end_time":1794873600,"results":[
				{"object":"organization.costs.result","amount":{"value":0.06,"currency":"usd"}},
				{"amount":{"value":0.04,"currency":"usd"}}]}],"has_more":false}`,
			check: func(t *testing.T, r usage.Reading) {
				if len(r.Costs) != 1 || r.Costs[0].Amount < 0.099 || r.Costs[0].Amount > 0.101 || r.Costs[0].Currency != "USD" {
					t.Errorf("costs %+v", r.Costs)
				}
			},
		},
		{
			name: "openrouter ordinary key", provider: "openrouter", env: "OPENROUTER_API_KEY", key: secret, path: "/api/v1/key",
			response: `{"data":{"usage":25.5,"limit":100,"limit_remaining":74.5,"limit_reset":"monthly","is_free_tier":true,"is_management_key":false}}`,
			check: func(t *testing.T, r usage.Reading) {
				c := r.Credits[0]
				if len(r.Credits) != 1 || c.Used != 25.5 || c.Limit != 100 || c.Balance != 74.5 || c.Kind != usage.CreditUsage || len(r.Notes) != 1 {
					t.Errorf("credits %+v notes %v", r.Credits, r.Notes)
				}
			},
		},
		{
			name: "openrouter key without limit", provider: "openrouter", env: "OPENROUTER_API_KEY", key: secret, path: "/api/v1/key",
			response: `{"data":{"usage":3,"limit":null,"limit_remaining":null}}`,
			check: func(t *testing.T, r usage.Reading) {
				if c := r.Credits[0]; c.HasLimit || c.HasBalance || !c.HasUsed {
					t.Errorf("credit %+v", c)
				}
			},
		},
		{
			name: "deepseek balance", provider: "deepseek", env: "DEEPSEEK_API_KEY", key: secret, path: "/user/balance",
			response: `{"is_available":false,"balance_infos":[{"currency":"CNY","total_balance":"110.00","granted_balance":"10.00","topped_up_balance":"100.00"}]}`,
			check: func(t *testing.T, r usage.Reading) {
				if len(r.Credits) != 2 || r.Credits[0].Kind != usage.CreditPrepaid || r.Credits[0].Balance != 100 ||
					r.Credits[1].Kind != usage.CreditGrant || r.Credits[1].Balance != 10 || r.Credits[0].Unit != "CNY" || len(r.Notes) != 1 {
					t.Errorf("credits %+v notes %v", r.Credits, r.Notes)
				}
			},
		},
		{
			name: "moonshot balance", provider: "moonshot", env: "MOONSHOT_API_KEY", key: secret, path: "/v1/users/me/balance",
			response: `{"code":0,"data":{"available_balance":49.58894,"voucher_balance":46.58893,"cash_balance":3.00001},"scode":"0x0","status":true}`,
			check: func(t *testing.T, r usage.Reading) {
				if len(r.Credits) != 2 || r.Credits[0].Balance != 3.00001 || r.Credits[1].Balance != 46.58893 || r.Credits[0].Unit != "USD" {
					t.Errorf("credits %+v", r.Credits)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.opts.Now = func() time.Time { return now }
			h.env[test.env] = test.key
			var seen atomic.Int32
			h.serve(test.provider, func(w http.ResponseWriter, r *http.Request) {
				seen.Add(1)
				if r.URL.Path != test.path || r.Method != http.MethodGet {
					t.Errorf("request %s %s", r.Method, r.URL.Path)
				}
				if test.header == "" && r.Header.Get("Authorization") != "Bearer "+test.key {
					t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
				}
				if test.header != "" && (r.Header.Get(test.header) != test.key || r.Header.Get("Authorization") != "" ||
					r.Header.Get("anthropic-version") != "2026-10-21") {
					t.Errorf("headers = %v", r.Header)
				}
				for name, want := range test.wantArgs {
					if got := r.URL.Query().Get(name); got != want {
						t.Errorf("query %s = %q, want %q", name, got, want)
					}
				}
				io.WriteString(w, test.response)
			})
			tracker := h.tracker()
			tracker.Poll(context.Background(), now)
			var account usage.Account
			for _, a := range tracker.Accounts() {
				if a.Provider == test.provider {
					account = a
				}
			}
			if account.Kind != usage.AccountAPI || account.Reading.State != usage.ReadingLive || seen.Load() == 0 {
				t.Fatalf("account %+v after %d requests", account, seen.Load())
			}
			test.check(t, account.Reading)
		})
	}
}

func TestOpenRouterManagementKeyAddsCredits(t *testing.T) {
	h := newHarness(t)
	h.env["OPENROUTER_API_KEY"] = secret
	var paths []string
	h.serve("openrouter", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/api/v1/credits" {
			io.WriteString(w, `{"data":{"total_credits":100.5,"total_usage":25.75}}`)
			return
		}
		io.WriteString(w, `{"data":{"usage":1,"is_management_key":true}}`)
	})
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	credits := tracker.Accounts()[0].Reading.Credits
	if !slices.Equal(paths, []string{"/api/v1/key", "/api/v1/credits"}) || len(credits) != 2 {
		t.Fatalf("paths %v credits %+v", paths, credits)
	}
	if c := credits[1]; c.Kind != usage.CreditPrepaid || c.Balance != 74.75 || c.Limit != 100.5 || c.Used != 25.75 {
		t.Errorf("prepaid credit = %+v", c)
	}
}

func TestOrdinaryKeyCannotReadBilling(t *testing.T) {
	tests := []struct{ provider, env, key string }{
		{"anthropic", "ANTHROPIC_API_KEY", "sk-ant-api03-" + secret},
		{"openai", "OPENAI_API_KEY", "sk-proj-" + secret},
	}
	for _, test := range tests {
		t.Run(test.provider, func(t *testing.T) {
			h := newHarness(t)
			h.env[test.env] = test.key
			var requests atomic.Int32
			h.serve(test.provider, func(http.ResponseWriter, *http.Request) { requests.Add(1) })
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			reading := tracker.Accounts()[0].Reading
			if requests.Load() != 0 || reading.State != usage.ReadingLogsOnly || len(reading.Notes) != 1 {
				t.Errorf("%d requests, reading %+v", requests.Load(), reading)
			}
		})
	}
}

func TestLogsOnlyProvidersAreNeverQueried(t *testing.T) {
	h := newHarness(t)
	h.env["GROQ_API_KEY"] = secret
	h.env["XAI_API_KEY"] = "other-" + secret
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	accounts := tracker.Accounts()
	if len(accounts) != 2 {
		t.Fatalf("accounts = %v", keys(accounts))
	}
	for _, account := range accounts {
		if account.Reading.State != usage.ReadingLogsOnly || len(account.Reading.Notes) == 0 {
			t.Errorf("%s reading = %+v", account.Key, account.Reading)
		}
	}
}

func TestKeyFailureWording(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"unauthorized", 401, "", msgDenied},
		{"forbidden", 403, "", msgDenied},
		{"server error", 500, "", "account endpoint returned HTTP 500"},
		{"not json", 200, "<html>", msgUnrecognized},
		{"wrong shape", 200, `{"nothing":1}`, msgUnrecognized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newHarness(t)
			h.env["DEEPSEEK_API_KEY"] = secret
			h.serve("deepseek", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			})
			tracker := h.tracker()
			tracker.Poll(context.Background(), at(100))
			if got := tracker.Accounts()[0].Reading.Error; got != test.want {
				t.Errorf("error = %q, want %q", got, test.want)
			}
		})
	}
}

func TestUnreachableEndpoint(t *testing.T) {
	h := newHarness(t)
	h.env["DEEPSEEK_API_KEY"] = secret
	server := h.serve("deepseek", func(http.ResponseWriter, *http.Request) {})
	server.Close()
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	if got := tracker.Accounts()[0].Reading.Error; got != msgUnreachable {
		t.Errorf("error = %q", got)
	}
}

func TestListedVariableMakesAKeyEligible(t *testing.T) {
	h := newHarness(t)
	h.env["MY_ADMIN"] = "any-" + secret
	h.opts.ExtraKeys = map[string][]string{"openai": {"MY_ADMIN"}}
	var requests atomic.Int32
	h.serve("openai", func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"data":[]}`)
	})
	tracker := h.tracker()
	tracker.Poll(context.Background(), at(100))
	if requests.Load() != 1 || tracker.Accounts()[0].Reading.State != usage.ReadingLive {
		t.Errorf("%d requests, reading %+v", requests.Load(), tracker.Accounts()[0].Reading)
	}
}

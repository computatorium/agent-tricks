package dash

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func TestWebScopeUsesExactKeysAndGroupsAccounts(t *testing.T) {
	h := webTestHandler(t)
	q := url.Values{"screen": {"accounts"}, "account": {"team,1"}, "provider": {"fast*"}, "filter": {"7d"}}
	_, f, err := h.m.webSelection(q)
	if err != nil || !f.Match(usage.Event{Provider: "fast*", Account: "team,1"}) ||
		f.Match(usage.Event{Provider: "fast", Account: "team,1"}) || f.Match(usage.Event{Provider: "fast*", Account: "team,12"}) {
		t.Fatalf("scope did not use exact keys: %s (%v)", f.String(), err)
	}
	s := usage.Snapshot{Accounts: []usage.Account{
		{Key: "b", Provider: "beta", Label: "Work"}, {Key: "a", Provider: "alpha", Label: "Work"}, {Key: "c", Provider: "alpha", Label: "Personal"},
	}}
	groups := webAccounts(s, nil)
	if len(groups) != 2 || groups[0].Value != "alpha" || len(groups[0].Groups) != 2 || groups[0].Groups[1].Value != "a" || groups[1].Groups[0].Value != "b" {
		t.Fatal(groups)
	}
}

func TestWebAccountSwitchRequiresListedIdentity(t *testing.T) {
	h := webTestHandler(t)
	fake := &fakeAccounts{current: "default"}
	h.m.o.Accounts = fake
	for _, body := range []string{`{"value":"login:claude/work","id":"old"}`, `{"value":"login:claude/work"}`} {
		res := webTestResponse(h, webTestRequest(h, "POST", "/api/accounts", body))
		if res.Code != http.StatusBadRequest || len(fake.calls()) != 0 {
			t.Fatal(res.Code, res.Body.String(), fake.calls())
		}
	}
}

func TestWebScopeLeavesUnassignedUsageWithItsProvider(t *testing.T) {
	now := time.Now()
	events := []usage.Event{
		{Time: now, Model: "shared", Session: "same", Provider: "beta", Harness: "foo", Input: 50, Cost: 3, HasCost: true},
		{Time: now, Model: "shared", Session: "same", Provider: "alpha", Harness: "bar", Input: 60},
	}
	s := usage.Snapshot{Now: now, Stats: usage.Aggregate(events, usage.NewPricer(nil, now, time.Hour), usage.Filter{}, now)}
	groups := webAccounts(s, nil)
	if len(groups) != 2 || len(groups[1].Groups) != 0 || groups[0].Value != "alpha" || groups[0].Metrics[1].Value != "—" || groups[1].Metrics[1].Value != "$3.00" {
		t.Fatalf("unassigned groups = %+v", groups)
	}
	if got := webProviderModels(s, "alpha").Table.Rows; len(got) != 1 || got[0].Cells[1] != "60" || got[0].Cells[2] != "—" {
		t.Errorf("provider's model share = %+v", got)
	}
	if got := modelProviders(s.Stats, "shared"); got != "alpha, beta" {
		t.Errorf("providers = %s", got)
	}
	for i, session := range s.Stats.Sessions {
		d := drill{usage.DimSession, sessionValue(session)}
		var f usage.Filter
		if err := d.apply(&f); err != nil || !f.Match(events[i]) || f.Match(events[1-i]) {
			t.Errorf("filter %s for %s: %v", f.String(), session.Harness, err)
		}
		if got := webSessionDetail(s, d.value); len(got) == 0 || got[1].Metrics[0].Value != groups[1-i].Metrics[0].Value {
			t.Errorf("session detail %+v", got)
		}
	}
}

func TestWebDetailSeparatesSelectorsFromSearch(t *testing.T) {
	h := webTestHandler(t)
	h.m.snap = usage.Snapshot{Accounts: []usage.Account{{Key: "key,one", Provider: "first"}}}
	filter, err := usage.ParseFilter("7d project:demo")
	if err != nil {
		t.Fatal(err)
	}
	before := filter.String()
	detail := h.m.webDetail(filter, drill{usage.DimAccount, "key,one"})
	if detail.Account != "key,one" || detail.Provider != "first" || detail.Range != usage.Range7d || detail.Filter != "project:demo" || filter.String() != before {
		t.Fatalf("lost filter state: %+v, %s", detail, filter.String())
	}
	filter, err = usage.ParseFilter("provider:fast*")
	if err != nil {
		t.Fatal(err)
	}
	detail = h.m.webDetail(filter, drill{usage.DimModel, "local"})
	if detail.Provider != "" || detail.Filter != "provider:fast* model:=local" {
		t.Errorf("pattern was placed into a selector: %+v", detail)
	}
}

func TestWebStartingScreenMatchesBrowserDefault(t *testing.T) {
	h := webTestHandler(t)
	for _, item := range h.m.webSettings() {
		if item.Name == "dash.screen" {
			if item.Value != "agents" {
				t.Errorf("starting screen is %q", item.Value)
			}
			return
		}
	}
	t.Fatal("missing dash.screen")
}

func TestWebProviderModelDetailKeepsOnlyItsShare(t *testing.T) {
	h := webTestHandler(t)
	now := time.Now()
	events := []usage.Event{
		{Time: now, Model: "shared", Provider: "alpha*", Input: 60},
		{Time: now, Model: "shared", Provider: "alpha2", Input: 50},
	}
	h.m.snap = usage.Snapshot{Now: now, Stats: usage.Aggregate(events, usage.NewPricer(nil, now, time.Hour), usage.Filter{}, now)}
	q := url.Values{"dimension": {"model"}, "value": {"shared"}, "model_provider": {"alpha*"}}
	d, err := h.m.queryDetail(usage.Filter{}, q)
	if err != nil || d.Provider != "alpha*" || d.Filter != "model:=shared" ||
		len(d.Groups) < 2 || d.Groups[0].Facts[0].Value != "alpha*" || d.Groups[1].Metrics[0].Value != "60" {
		t.Fatalf("provider detail %+v, %v", d, err)
	}
	q.Del("model_provider")
	d, err = h.m.queryDetail(usage.Filter{}, q)
	if err != nil || d.Provider != "" || d.Groups[1].Metrics[0].Value != "110" {
		t.Fatalf("combined detail %+v, %v", d, err)
	}
}

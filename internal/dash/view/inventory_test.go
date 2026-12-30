package view

import (
	"testing"

	"agenttricks/internal/login"
	"agenttricks/internal/usage"
)

func TestAccountsJoinTrackedAndConfiguredLogins(t *testing.T) {
	snap := usage.Snapshot{
		Offline:  true,
		Accounts: []usage.Account{{Key: "tracked", Provider: "anthropic", Harness: "claude", LoginID: "work", Nickname: "WORK"}},
	}
	logins := []login.HarnessStatus{
		{Harness: "claude", Accounts: []login.Listed{
			{Account: login.Account{ID: login.DefaultID, Nickname: login.DefaultID}},
			{Account: login.Account{ID: "work", Nickname: "work"}, Login: login.LoginUnknown},
		}},
		{Harness: "pi", Accounts: []login.Listed{
			{Account: login.Account{ID: login.DefaultID, Nickname: login.DefaultID}},
			{Account: login.Account{ID: "work", Nickname: "work"}, Login: login.LoginSignedOut},
		}},
	}
	got := Accounts(snap, logins)
	if len(got) != 2 {
		t.Fatalf("accounts = %+v", got)
	}
	if first := got[0]; first.Key != "tracked" || !first.Managed || first.RegistryOnly {
		t.Errorf("tracked account = %+v", first)
	}
	if second := got[1]; second.Key != "login:pi/work" || !second.RegistryOnly || second.Provider != "" || second.Listed.Login != login.LoginSignedOut {
		t.Errorf("registry-only account = %+v", second)
	}
	snap.Filter = usage.Filter{Harnesses: []string{"pi"}}
	if got := Accounts(snap, logins); len(got) != 1 || !got[0].RegistryOnly {
		t.Errorf("Pi account filter = %+v", got)
	}
	snap.Filter = usage.Filter{Providers: []string{"anthropic"}}
	if got := Accounts(snap, logins); len(got) != 1 || got[0].RegistryOnly {
		t.Errorf("Anthropic account filter = %+v", got)
	}
}

func TestHarnessesUseDetectionAndUsage(t *testing.T) {
	snap := usage.Snapshot{
		Harnesses: []usage.HarnessStatus{
			{ID: "claude", Name: "Claude Code", Installed: true},
			{ID: "cursor", Name: "Cursor"},
			{ID: "codex", Name: "Codex", Files: 3},
		},
		Stats: usage.Stats{Harnesses: map[usage.HarnessKey]usage.Row{{Harness: "pi"}: {Requests: 1}}},
	}
	got := Harnesses(snap)
	if len(got) != 3 || got[0].ID != "claude" || got[1].ID != "codex" || got[2].ID != "pi" {
		t.Errorf("relevant harnesses = %+v", got)
	}
}

func TestAccountsRecoverLocalLimitsAndKeepQueryDiagnostics(t *testing.T) {
	snap := usage.Snapshot{
		Accounts: []usage.Account{
			{Key: "offline", Provider: "openai", Reading: usage.Reading{State: usage.ReadingUnavailable, Error: "sign in again"}},
			{Key: "live", Provider: "anthropic", Reading: usage.Reading{State: usage.ReadingLive, Windows: []usage.Window{{Used: .6}}}},
		},
		Plans: []usage.Plan{
			{Account: "offline", State: usage.ReadingLocal, Windows: []usage.Window{{Used: .4}}},
			{Account: "live", State: usage.ReadingLocal, Windows: []usage.Window{{Used: .9}}},
		},
	}
	accounts := Accounts(snap, nil)
	if offline := accounts[0].Reading; offline.State != usage.ReadingLocal || offline.Windows[0].Used != .4 || offline.Error != "sign in again" {
		t.Errorf("recovered account reading = %+v", offline)
	}
	if live := accounts[1].Reading; live.State != usage.ReadingLive || live.Windows[0].Used != .6 {
		t.Errorf("live account reading = %+v", live)
	}
	if original := snap.Accounts[0].Reading; len(original.Windows) != 0 || original.State != usage.ReadingUnavailable {
		t.Errorf("source reading changed: %+v", original)
	}
}

func TestThresholdFiltersDoNotRestoreExcludedAccountsOrPlans(t *testing.T) {
	snap := usage.Snapshot{
		Filter: usage.Filter{MaxCost: 5},
		Stats:  usage.Stats{Accounts: map[string]usage.Row{"small": {Cost: 1}}},
		Accounts: []usage.Account{
			{Key: "small", Provider: "openai"},
			{Key: "excluded", Provider: "openai"},
		},
		Plans: []usage.Plan{
			{Account: "small", Provider: "openai"},
			{Account: "excluded", Provider: "openai"},
		},
	}
	if accounts := Accounts(snap, nil); len(accounts) != 1 || accounts[0].Key != "small" {
		t.Errorf("filtered accounts = %+v", accounts)
	}
	if plans := Plans(snap); len(plans) != 1 || plans[0].Account != "small" {
		t.Errorf("filtered plans = %+v", plans)
	}
}

func TestSignedInDefaultLoginWithoutBillingRemainsVisible(t *testing.T) {
	logins := []login.HarnessStatus{
		{Harness: "pi", Accounts: []login.Listed{
			{Account: login.Account{ID: login.DefaultID, Nickname: login.DefaultID}, Login: login.LoginSignedIn},
			{Account: login.Account{ID: "work", Nickname: "work"}, Login: login.LoginSignedOut},
		}},
		{Harness: "claude", Accounts: []login.Listed{
			{Account: login.Account{ID: login.DefaultID, Nickname: login.DefaultID}, Login: login.LoginUnknown},
		}},
	}
	accounts := Accounts(usage.Snapshot{Offline: true}, logins)
	if len(accounts) != 2 || accounts[0].Key != "login:pi/default" || !accounts[0].Managed ||
		!accounts[0].RegistryOnly || accounts[1].Key != "login:pi/work" {
		t.Errorf("accounts = %+v", accounts)
	}
}

func TestRenamingCannotMoveBillingToAReusedNickname(t *testing.T) {
	s := usage.Snapshot{Accounts: []usage.Account{{Key: "paid", Harness: "claude", LoginID: "first", Nickname: "work"}}}
	logins := []login.HarnessStatus{{Harness: "claude", Accounts: []login.Listed{
		{Account: login.Account{ID: "second", Nickname: "work"}},
		{Account: login.Account{ID: "first", Nickname: "studio"}},
	}}}
	rows := Accounts(s, logins)
	if len(rows) != 2 || rows[0].Nickname != "studio" || rows[0].Listed.ID != "first" ||
		rows[1].Listed.ID != "second" || !rows[1].RegistryOnly {
		t.Fatalf("stale billing row: %+v", rows)
	}
	logins[0].Accounts = logins[0].Accounts[:1]
	if got := Accounts(s, logins); len(got) != 2 || got[0].Managed {
		t.Fatalf("old name switched to another login: %+v", got)
	}
}

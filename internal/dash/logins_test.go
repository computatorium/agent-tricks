package dash

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/testenv"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

// sentinel stands for a credential; nothing the dashboard shows may hold it.
const sentinel = "sk-ant-oat01-never-shown"

// fakeAccounts is ax account with a fixed pair of Claude Code accounts and a
// record of what was asked of it.
type fakeAccounts struct {
	mu      sync.Mutex
	home    string
	current string // the nickname new launches use
	useErr  error
	used    []string // harness/name/scope of each Use
}

func (f *fakeAccounts) Status(string) ([]login.HarnessStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	def := login.Account{Harness: "claude", ID: login.DefaultID, Nickname: login.DefaultID}
	work := login.Account{Harness: "claude", ID: "work", Nickname: "work", Dir: filepath.Join(f.home, "work")}
	var accounts []login.Listed
	for _, a := range []login.Account{def, work} {
		accounts = append(accounts, login.Listed{Account: a, Login: login.LoginSignedIn, Selected: a.Nickname == f.current})
	}
	choice := accounts[0]
	if f.current == "work" {
		choice = accounts[1]
	}
	return []login.HarnessStatus{{Harness: "claude", DisplayName: "Claude Code", Accounts: accounts,
		Current: &login.Choice{Account: choice.Account, Source: login.SourceGlobal}}}, nil
}

func (f *fakeAccounts) UseForLaunch(_ context.Context, expected login.Account) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.used = append(f.used, expected.Harness+"/"+expected.ID+"/global")
	if f.useErr != nil {
		return f.useErr
	}
	f.current = expected.ID
	return nil
}

func (f *fakeAccounts) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.used...)
}

// fakeRegistry is the registry usage reads: the default directory and work.
type fakeRegistry struct{ home string }

func (r fakeRegistry) UsageAccounts() ([]login.Account, error) {
	return []login.Account{
		{Harness: "claude", ID: "work", Nickname: "work", Dir: filepath.Join(r.home, "work")},
		{Harness: "claude", ID: login.DefaultID, Nickname: login.DefaultID, Dir: filepath.Join(r.home, ".claude")},
	}, nil
}

// accountsDash starts the dashboard on the accounts screen with two Claude
// Code accounts and returns the fake behind them.
func accountsDash(t *testing.T, current string, useErr error) (*harness, *fakeAccounts) {
	t.Helper()
	fake := &fakeAccounts{current: current, useErr: useErr}
	h := start(t, setup{options: map[string]string{"dash.screen": "accounts"}, accounts: func(home string) (Accounts, app.Logins) {
		fake.home = home
		for dir, email := range map[string]string{filepath.Join(home, "work"): "w@x.com", filepath.Join(home, ".claude"): "me@x.com"} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			config := `{"oauthAccount":{"emailAddress":"` + email + `","organizationType":"claude_max"}}`
			if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return fake, fakeRegistry{home}
	}})
	t.Cleanup(func() { h.dev.Send(tui.Ctrl('c')) })
	h.waitFor("work (w@x.com)")
	return h, fake
}

func TestAccountsScreenShowsNicknamesAndWhoNewLaunchesUse(t *testing.T) {
	h, _ := accountsDash(t, "work", nil)
	h.waitFor("used by")
	if line := h.lineWith("work (w@x.com)"); !strings.Contains(line, "new launches") {
		t.Errorf("the account new launches use is not marked: %q", line)
	}
	if line := h.lineWith("default (me@x.com)"); strings.Contains(line, "new launches") {
		t.Errorf("the other account is marked: %q", line)
	}
	if strings.Contains(h.text(), sentinel) {
		t.Error("a credential is on screen")
	}
}

func TestUMakesTheSelectedAccountTheOneNewLaunchesUse(t *testing.T) {
	h, fake := accountsDash(t, "default", nil)
	h.press(tui.Key{Code: tui.KeyDown}) // neither account has spend, so the default is first and work second
	h.press(tui.Char('u'))
	h.waitFor("new launches use work")
	if got := fake.calls(); len(got) != 1 || got[0] != "claude/work/global" {
		t.Errorf("Use was called as %v, want claude/work/global", got)
	}
	h.waitUntil(func(screen string) bool {
		return strings.Contains(lineContaining(screen, "work (w@x.com)"), "new launches")
	}, "the mark moving to work")
}

func TestUWithAnAccountAxDoesNotManageSaysHowToAddIt(t *testing.T) {
	h := start(t, setup{options: map[string]string{"dash.screen": "accounts"}, accounts: func(home string) (Accounts, app.Logins) {
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		config := `{"oauthAccount":{"emailAddress":"me@x.com","organizationType":"claude_max"}}`
		if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		return &fakeAccounts{home: home}, nil
	}})
	h.waitFor("me@x.com")
	h.press(tui.Char('u'))
	h.waitFor("hint: ax account add claude NAME --adopt DIR")
	if !strings.Contains(h.text(), "ax: cannot use me@x.com for new launches: ax account does not manage it") {
		t.Errorf("the status line is not the R14 shape:\n%s", h.text())
	}
}

func TestAFailedSwitchShowsTheErrorInTheStatusLine(t *testing.T) {
	failed := failure.New("cannot switch Claude Code login", "claude is running").WithHint("quit claude, then ax account use claude work")
	h, fake := accountsDash(t, "default", failed)
	h.press(tui.Key{Code: tui.KeyDown})
	h.press(tui.Char('u'))
	h.waitFor("hint: quit claude, then ax account use claude work")
	if !strings.Contains(h.text(), "ax: cannot switch Claude Code login: claude is running") {
		t.Errorf("the failure is not shown whole:\n%s", h.text())
	}
	if got := fake.calls(); len(got) != 1 {
		t.Errorf("Use calls = %v, want one", got)
	}
}

func TestAnOverriddenChoiceIsSaidSo(t *testing.T) {
	view := loginView{{Harness: "claude", Accounts: []login.Listed{
		{Account: login.Account{Harness: "claude", ID: "default", Nickname: "default"}},
		{Account: login.Account{Harness: "claude", ID: "work", Nickname: "work"}}},
		Current: &login.Choice{Account: login.Account{Harness: "claude", ID: "default", Nickname: "default"}, Source: login.SourceShell}}}
	a := usage.Account{Harness: "claude", Nickname: "work", LoginID: "work"}
	listed, _, _ := view.find(a)
	got := switched(nil, view, a, listed)
	if !strings.Contains(got, "default is used here: set for this shell") {
		t.Errorf("status = %q", got)
	}
	if got := switched(errors.New("boom"), view, a, listed); !strings.HasPrefix(got, "ax: boom") {
		t.Errorf("a failure reads %q, want the ax: line", got)
	}
}

func TestAccountDetailShowsDirectoryLoginAndSelection(t *testing.T) {
	s := rowsSnapshot()
	s.Accounts[0].Nickname, s.Accounts[0].Harness, s.Accounts[0].LoginID = "work", "claude", "work"
	view := loginView{{Harness: "claude", Accounts: []login.Listed{
		{Account: login.Account{Harness: "claude", ID: "default", Nickname: "default"}, Login: login.LoginSignedIn},
		{Account: login.Account{Harness: "claude", ID: "work", Nickname: "work", Dir: "/home/me/.claude-work"}, Login: login.LoginSignedIn, Selected: true, Everywhere: true}},
		Current: &login.Choice{Account: login.Account{Harness: "claude", ID: "work", Nickname: "work"}, Source: login.SourceGlobal}}}
	for _, unicode := range []bool{true, false} {
		theme := tui.DefaultTheme()
		theme.Unicode = unicode
		lines := plainOf(detailLines(theme, s, sampleOverview(), view, drill{usage.DimAccount, "anthropic/max-1"}, 100))
		all := strings.Join(lines, "\n")
		for _, want := range []string{"ax account", "/home/me/.claude-work", "signed-in", "this account", "chosen with ax account use", "its login is the default one"} {
			if !strings.Contains(all, want) {
				t.Errorf("unicode=%v: the account detail lacks %q:\n%s", unicode, want, all)
			}
		}
		testenv.CheckProse(t, "account detail", proseOf(detailLines(theme, s, sampleOverview(), view, drill{usage.DimAccount, "anthropic/max-1"}, 60))...)
	}
	plain := strings.Join(plainOf(detailLines(tui.DefaultTheme(), s, sampleOverview(), nil, drill{usage.DimAccount, "anthropic/max-1"}, 100)), "\n")
	if strings.Contains(plain, "ax account") {
		t.Errorf("an account ax account does not manage has an ax account section:\n%s", plain)
	}
}

func TestUsedByColumnAppearsOnlyOnceAccountsAreManaged(t *testing.T) {
	s := rowsSnapshot()
	s.Accounts[0].Nickname, s.Accounts[0].Harness, s.Accounts[0].LoginID = "work", "claude", "work"
	managed := loginView{{Harness: "claude", Accounts: []login.Listed{
		{Account: login.Account{Harness: "claude", ID: "default", Nickname: "default"}},
		{Account: login.Account{Harness: "claude", ID: "work", Nickname: "work"}, Selected: true, Everywhere: true}}}}
	tests := []struct {
		name    string
		view    loginView
		columns int
		mark    string
	}{
		{"nothing managed", nil, 7, ""},
		{"only the default account", loginView{{Harness: "claude", Accounts: []login.Listed{{Account: login.Account{ID: "default"}}}}}, 7, ""},
		{"managed", managed, 8, "new launches · everywhere"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := accountsGrid(s, test.view, true)
			if len(g.columns) != test.columns {
				t.Fatalf("%d columns, want %d", len(g.columns), test.columns)
			}
			if test.mark != "" && g.rows[0].cells[1].Plain() != test.mark {
				t.Errorf("the mark is %q, want %q", g.rows[0].cells[1].Plain(), test.mark)
			}
			for _, row := range g.rows {
				if len(row.cells) != len(g.columns) || len(row.sort) != len(g.columns) {
					t.Errorf("a row has %d cells and %d sort keys for %d columns", len(row.cells), len(row.sort), len(g.columns))
				}
			}
		})
	}
}

func TestUIsOneBindingOnTheAccountsScreenOnly(t *testing.T) {
	var found int
	for _, b := range bindings() {
		if b.act == actUse {
			found++
			if b.scope != scopeAccounts || b.name != "u" || b.hint != "u use" {
				t.Errorf("the u binding is %+v", b)
			}
		}
	}
	if found != 1 {
		t.Fatalf("%d bindings for u, want one", found)
	}
	for _, spec := range screenList() {
		hints := footerHints(spec, false, 300, true)
		if has := strings.Contains(hints, "u use"); has != (spec.id == screenAccounts) {
			t.Errorf("screen %s: footer %q, u use shown = %v", spec.id, hints, has)
		}
		_, bound := find(spec, tui.Char('u'))
		if bound != (spec.id == screenAccounts) {
			t.Errorf("screen %s: u bound = %v", spec.id, bound)
		}
	}
	var listed bool
	for _, section := range Reference() {
		for _, row := range section.Rows {
			if row.Keys == "u" && section.Title == "Keys on the accounts screen" {
				listed = true
			}
		}
	}
	if !listed {
		t.Error("the reference does not list u under the accounts screen")
	}
}

// lineContaining is the line of a screen that holds text.
func lineContaining(screen, text string) string {
	for _, line := range strings.Split(screen, "\n") {
		if strings.Contains(line, text) {
			return line
		}
	}
	return ""
}

func TestRegistryOnlyAccountAppearsWithoutInventedBilling(t *testing.T) {
	snap := usage.Snapshot{Now: now, Offline: true}
	view := loginView{{Harness: "pi", DisplayName: "Pi", Accounts: []login.Listed{
		{Account: login.Account{ID: login.DefaultID, Nickname: login.DefaultID}},
		{Account: login.Account{ID: "work", Nickname: "work", Dir: "/configs/pi/work"}, Login: login.LoginSignedOut},
	}}}
	g := accountsGrid(snap, view, true)
	if len(g.rows) != 1 {
		t.Fatalf("registry-only accounts = %v", g.rows)
	}
	for _, column := range g.columns {
		if slices.Contains([]string{"provider", "billing", "limits", "usage cost"}, column.Title) {
			t.Errorf("registry-only accounts have an empty %s column", column.Title)
		}
	}
	d := g.rows[0].drill
	if title := detailTitle(snap, view, d); title != "work" {
		t.Errorf("detail title = %q", title)
	}
	detail := strings.Join(plainOf(detailLines(tui.DefaultTheme(), snap, sampleOverview(), view, d, 90)), "\n")
	for _, want := range []string{"signed-out", "No attributed usage", "/configs/pi/work"} {
		if !strings.Contains(detail, want) {
			t.Errorf("registry-only detail lacks %q:\n%s", want, detail)
		}
	}
	if strings.Contains(detail, "$0") || strings.Contains(detail, "subscription") {
		t.Errorf("registry-only account implied billing:\n%s", detail)
	}
}

func slotOnlyLogins() loginView {
	return loginView{{Harness: "agy", DisplayName: "Antigravity CLI", Placements: []login.Placement{login.PlacementSlot},
		Accounts: []login.Listed{{Account: login.Account{Harness: "agy", ID: "work", Nickname: "work"}, Login: login.LoginParked}},
	}}
}

func TestTerminalDoesNotSwitchMachineLoginForNewLaunches(t *testing.T) {
	m := testModel(t, 100, 30, true)
	accounts := &fakeAccounts{}
	m.o.Accounts = accounts
	m.snap = usage.Snapshot{Offline: true}
	m.logins = slotOnlyLogins()
	m.screen = screenAccounts
	m.tableFor(screenAccounts).Selected = 0
	m.useAccount()
	if !strings.Contains(m.status, "Antigravity CLI has one login per computer") ||
		!strings.Contains(m.status, "ax account use agy work") || m.using || len(accounts.calls()) > 0 {
		t.Fatalf("slot-only action status = %q, switching = %v, calls = %v", m.status, m.using, accounts.calls())
	}
}

func TestDashboardReloadsAccountSourcesOnlyWhenNeeded(t *testing.T) {
	m := webTestHandler(t).m
	accounts := &fakeAccounts{home: t.TempDir(), current: login.DefaultID}
	m.o.Accounts = accounts
	check := func(want bool) {
		t.Helper()
		m.readLogins()
		m.applyPosted()
		select {
		case <-m.reconf:
			if !want {
				t.Fatal("unnecessary rescan of account directories")
			}
		default:
			if want {
				t.Fatal("changed directories did not request a rescan")
			}
		}
	}
	check(false)
	accounts.current = "work"
	check(false)
	accounts.home = t.TempDir()
	check(true)
	check(false)
	m.loginsSeen[0].Accounts[1].Nickname = "renamed"
	check(true)
	m.loginsSeen[0].Accounts = m.loginsSeen[0].Accounts[:1]
	check(true)
	m.o.Accounts = noAccounts{}
	check(true)
}

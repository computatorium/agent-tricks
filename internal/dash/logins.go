package dash

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"agenttricks/internal/dash/view"
	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// Accounts is the part of ax account the dashboard uses. *login.Manager is
// the real one; tests pass a fake, so none touches the machine's logins.
type Accounts interface {
	Status(harness string) ([]login.HarnessStatus, error)
	Use(ctx context.Context, harness, name string, scope login.Scope) (login.Used, error)
}

// loginView is what ax account says about each harness's accounts. It holds
// no credential: login.Listed carries none.
type loginView []login.HarnessStatus

// find returns the ax account a usage account is, matched by harness and
// nickname. Only a harness with accounts of its own is named, so an account
// that ax account does not manage is not found.
func (v loginView) find(a usage.Account) (login.Listed, login.HarnessStatus, bool) {
	if a.Nickname == "" {
		return login.Listed{}, login.HarnessStatus{}, false
	}
	for _, h := range v {
		if h.Harness != a.Harness {
			continue
		}
		for _, listed := range h.Accounts {
			if strings.EqualFold(listed.Nickname, a.Nickname) {
				return listed, h, true
			}
		}
	}
	return login.Listed{}, login.HarnessStatus{}, false
}

// usedBy says which launches use an account: the new ones, and the ones that
// follow the harness's default login.
func usedBy(listed login.Listed, dot string) string {
	var parts []string
	if listed.Selected {
		parts = append(parts, "new launches")
	}
	if listed.Everywhere {
		parts = append(parts, "everywhere")
	}
	return strings.Join(parts, dot)
}

// sourceText says why a launch uses the account it does, by Source.
var sourceText = map[login.Source]string{
	login.SourcePassthrough: "the harness's own directory variable is set",
	login.SourceShell:       "set for this shell",
	login.SourceProject:     "bound to this project",
	login.SourceGlobal:      "chosen with ax account use",
	login.SourceDefault:     "nothing chosen yet",
}

// managed shows what ax account knows about an account: its directory, its
// login and which launches use it. An account ax does not manage shows none.
func (p *pane) managed(a view.Account) {
	if !a.Managed {
		return
	}
	listed, harness := a.Listed, a.Status
	dot := report.Dot(p.unicode())
	p.section("ax account")
	p.text("nickname", listed.Nickname)
	p.text("directory", directoryOf(listed))
	p.text("login", string(listed.Login))
	if harness.Current != nil {
		choice := "another account"
		if harness.Current.Account.ID == listed.ID {
			choice = "this account"
		}
		p.text("new launches", choice+dot+sourceText[harness.Current.Source])
	}
	if listed.Everywhere {
		p.text("everywhere", "its login is the default one, for IDE extensions and desktop apps")
	}
}

// directoryOf is where an account's files are, or what stands for it when it
// has no directory of its own.
func directoryOf(listed login.Listed) string {
	if listed.Dir != "" {
		return listed.Dir
	}
	return "the harness's default"
}

// readLogins reads ax account's view on the refresh goroutine and posts it
// when it changed. A registry that cannot be read leaves the last view and
// is not an error here: ax account status says what is wrong with it.
func (m *model) readLogins() {
	status, err := m.o.Accounts.Status("")
	if err != nil || reflect.DeepEqual(m.loginsSeen, loginView(status)) {
		return
	}
	m.loginsSeen = status
	m.post(func(m *model) { m.logins, m.loginSeq = status, m.loginSeq+1 })
}

// useAccount makes the selected account the one new launches use, as
// ax account use does with no scope. The switch runs off the input loop and
// its outcome, or why it failed, comes back to the status line.
func (m *model) useAccount() {
	if m.using {
		return
	}
	d, ok := m.selectedDrill()
	if !ok {
		m.status = "no account is selected"
		return
	}
	a, listed, err := launchAccountFor(m.snap, m.logins, d.value)
	if err != nil {
		m.status = statusOf(err)
		return
	}
	m.using, m.status = true, "switching new launches to "+listed.Nickname
	accounts, ctx, harness := m.o.Accounts, m.ctx, a.Harness
	m.run(func() func(*model) {
		_, err := accounts.Use(ctx, harness, listed.ID, login.ScopeGlobal)
		status, readErr := accounts.Status("")
		return func(m *model) {
			m.using = false
			if readErr == nil {
				m.logins, m.loginSeq = status, m.loginSeq+1
			}
			m.status = switched(err, m.logins, a, listed)
		}
	})
}

// launchAccountFor resolves a row to a managed account that can be selected
// for new launches without a machine-wide credential swap.
func launchAccountFor(s usage.Snapshot, logins loginView, key string) (usage.Account, login.Listed, error) {
	a, _ := accountRecord(s, logins, key)
	if !a.Managed {
		return a.Account, login.Listed{}, unmanaged(a.Account)
	}
	return a.Account, a.Listed, login.CheckLaunchSwitch(a.Harness, a.Listed.ID)
}

// unmanaged is why an account cannot be switched to: ax account has no
// account of that name for it.
func unmanaged(a usage.Account) error {
	e := failure.New("cannot use "+report.Clean(a.Display())+" for new launches", "ax account does not manage it").Misuse()
	if slices.Contains(login.Names(), a.Harness) {
		return e.WithHint("ax account add %s NAME --adopt DIR", a.Harness)
	}
	return e
}

// switched is the status line after a switch: the new state, or R14's
// message. A choice the shell or project overrides is said so, because the
// user would otherwise see no change.
func switched(err error, view loginView, a usage.Account, listed login.Listed) string {
	if err != nil {
		return statusOf(err)
	}
	if _, harness, ok := view.find(a); ok && harness.Current != nil && harness.Current.Account.ID != listed.ID {
		return "saved " + listed.Nickname + " as the choice for new launches, but " + harness.Current.Account.Nickname + " is used here: " + sourceText[harness.Current.Source]
	}
	return "new launches use " + listed.Nickname
}

// statusOf puts a failure on one line, the way the command line prints it on
// two: what failed, then the hint.
func statusOf(err error) string { return strings.Join(failure.Lines(err), " ") }

// accountRecord resolves a row using the same inventory as the accounts screen.
func accountRecord(s usage.Snapshot, logins loginView, key string) (view.Account, bool) {
	for _, a := range view.Accounts(s, logins) {
		if a.Key == key {
			return a, true
		}
	}
	return view.Account{}, false
}

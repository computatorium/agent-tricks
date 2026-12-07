package login

import (
	"os"

	"agenttricks/internal/failure"
)

// Session is a harness command that acts on one account: its argument
// vector and the environment change that points the harness at the account.
type Session struct {
	Account Account
	Argv    []string // Argv[0] is the harness program found outside the launcher directory
	Set     map[string]string
	Unset   []string
	goos    string
}

// Environ applies the session's change to base, the environment as
// os.Environ gives it.
func (s Session) Environ(base []string) []string {
	return environment{list: base, goos: s.goos}.change(s.Set, s.Unset)
}

// Find returns the account a name refers to, by id or nickname. An unknown
// name fails with the accounts there are and the nearest one.
func (m *Manager) Find(harness, name string) (Account, error) {
	a, err := Lookup(harness)
	if err != nil {
		return Account{}, err
	}
	r, err := m.load()
	if err != nil {
		return Account{}, err
	}
	account, ok := r.find(a.Name, name)
	if !ok {
		return Account{}, r.unknownAccount(a, name)
	}
	return account, nil
}

// SignIn is the harness's sign-in command for the account. Run it with the
// terminal attached: it prompts. The harness program is the one found past
// the launcher directory, so the launcher cannot answer for another account.
func (m *Manager) SignIn(harness, name string) (Session, error) {
	return m.session(harness, name, "sign in to", func(a Adapter) []string { return a.Login })
}

// SignOut is the harness's sign-out command for the account.
func (m *Manager) SignOut(harness, name string) (Session, error) {
	return m.session(harness, name, "sign out of", func(a Adapter) []string { return a.Logout })
}

func (m *Manager) session(harness, name, doing string, command func(Adapter) []string) (Session, error) {
	a, err := Lookup(harness)
	if err != nil {
		return Session{}, err
	}
	r, err := m.load()
	if err != nil {
		return Session{}, err
	}
	account, ok := r.find(a.Name, name)
	if !ok {
		return Session{}, r.unknownAccount(a, name)
	}
	choice, err := m.chosen(a, r, account, SourceShell, doing)
	if err != nil {
		return Session{}, err
	}
	argv := command(a)
	if len(argv) == 0 {
		return Session{}, failure.New("cannot "+doing+" "+account.Nickname, a.DisplayName()+" has no command for it").
			WithHint("%s", a.noCommandHint(account, doing))
	}
	exe, _ := os.Executable() // without it only the launcher directory is skipped
	binary, err := m.findBinary(a, m.env("PATH"), exe)
	if err != nil {
		return Session{}, err
	}
	set, unset := envFor(a, choice.Dir)
	return Session{Account: account, Argv: append([]string{binary}, argv[1:]...), Set: set, Unset: unset, goos: m.machine.GOOS}, nil
}

// noCommandHint says what to do where the harness offers no command.
func (a Adapter) noCommandHint(account Account, doing string) string {
	if !a.Supports(PlacementDir) {
		return "ax account use " + a.Name + " " + account.Nickname + ", then " + doing + " " + a.Binary() + " itself"
	}
	return "run " + a.Binary() + " and " + doing + " there"
}

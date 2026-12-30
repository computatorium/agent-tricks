package login

import (
	"os"
	"path/filepath"

	"agenttricks/internal/enum"
)

// LoginState is what ax can tell about an account's login without reading
// a secret.
type LoginState string

const (
	LoginSignedIn  LoginState = "signed-in"  // the harness's files say it is signed in
	LoginSignedOut LoginState = "signed-out" // no login where the harness looks
	LoginParked    LoginState = "parked"     // waiting in ax's secure-store entry for a switch back
	LoginUnknown   LoginState = "unknown"    // only reading the secure store could tell
)

// LoginStates lists every LoginState.
func LoginStates() []LoginState {
	return []LoginState{LoginSignedIn, LoginSignedOut, LoginParked, LoginUnknown}
}

// ParseLoginState parses a LoginState name.
func ParseLoginState(text string) (LoginState, error) {
	return enum.Parse("login state", text, LoginStates())
}

// Listed is one account as listings show it. It carries no token,
// fingerprint or key.
type Listed struct {
	Account
	Label      string     `json:"label,omitempty"` // the best name from its files: email or providers
	Identity   Identity   `json:"identity"`
	Login      LoginState `json:"login"`
	Selected   bool       `json:"selected"`   // a launch here uses it
	Everywhere bool       `json:"everywhere"` // its login is the harness's default one
}

// List returns a harness's accounts, the default first; "" lists every
// harness's, in table order.
func (m *Manager) List(harness string) ([]Listed, error) {
	adapters, err := pick(harness)
	if err != nil {
		return nil, err
	}
	r, err := m.load()
	if err != nil {
		return nil, err
	}
	var out []Listed
	for _, a := range adapters {
		out = append(out, m.listed(a, r)...)
	}
	return out, nil
}

func pick(harness string) ([]Adapter, error) {
	if harness == "" {
		return Adapters(), nil
	}
	a, err := Lookup(harness)
	return []Adapter{a}, err
}

func (m *Manager) listed(a Adapter, r *Registry) []Listed {
	selected := ""
	if choice, err := m.choose(a, r); err == nil {
		selected = choice.Account.ID
	}
	var out []Listed
	for _, account := range r.accounts(a.Name) {
		var identity Identity
		if !m.offline {
			identity = a.Identify(m.machine, account.Dir)
		}
		out = append(out, Listed{Account: account, Label: identity.Label(), Identity: identity,
			Login: m.loginState(a, r, account, identity), Selected: account.ID == selected,
			Everywhere: a.Supports(PlacementSlot) && r.occupant(a.Name) == account.ID})
	}
	return out
}

// loginState decides from files alone. A login kept in the secure store is
// judged by the account record the harness writes at sign-in, because
// reading the entry would reveal it.
func (m *Manager) loginState(a Adapter, r *Registry, account Account, identity Identity) LoginState {
	occupant := r.occupant(a.Name) == account.ID
	switch {
	case account.Parked:
		return LoginParked
	case !a.Supports(PlacementDir) && occupant:
		return LoginUnknown
	case !a.Supports(PlacementDir):
		return LoginSignedOut
	}
	place := account.Dir
	if occupant {
		place = ""
	}
	loc, err := a.Live(m.machine, place)
	if err != nil {
		return LoginUnknown
	}
	if loc.File != "" {
		if info, err := os.Stat(loc.File); err == nil && info.Size() > 0 {
			return LoginSignedIn
		}
		return LoginSignedOut
	}
	switch {
	case m.offline:
		return LoginUnknown // only the account record could tell, and offline reads none
	case identity.Known():
		return LoginSignedIn
	}
	return LoginSignedOut
}

// HarnessStatus is everything Status knows about one harness.
type HarnessStatus struct {
	Harness     string      `json:"harness"`
	DisplayName string      `json:"display_name"`
	Placements  []Placement `json:"placements"`
	Current     *Choice     `json:"current,omitempty"`
	CurrentErr  string      `json:"current_error,omitempty"` // why no account could be chosen
	Accounts    []Listed    `json:"accounts"`
	Problems    []Problem   `json:"problems,omitempty"`
	Pending     bool        `json:"pending_switch,omitempty"` // a crash interrupted a switch; Recover finishes it
	Cannot      []string    `json:"cannot,omitempty"`
}

// Status reports each harness's accounts, which one a launch here uses and
// why, broken links, and an interrupted switch; "" means every harness.
func (m *Manager) Status(harness string) ([]HarnessStatus, error) {
	adapters, err := pick(harness)
	if err != nil {
		return nil, err
	}
	r, err := m.load()
	if err != nil {
		return nil, err
	}
	var out []HarnessStatus
	for _, a := range adapters {
		s := HarnessStatus{Harness: a.Name, DisplayName: a.DisplayName(), Placements: a.Placements, Accounts: m.listed(a, r), Cannot: a.Cannot}
		if choice, err := m.choose(a, r); err != nil {
			s.CurrentErr = err.Error()
		} else {
			s.Current = &choice
		}
		for _, account := range r.accounts(a.Name) {
			if receipt, ok, err := m.Receipt(a.Name, account.ID); err == nil && ok {
				s.Problems = append(s.Problems, m.checkLayout(receipt)...)
			}
		}
		_, s.Pending, _ = m.loadJournal(a.Name) // an unreadable journal shows as none; Recover reports it
		out = append(out, s)
	}
	return out, nil
}

// UsageAccounts takes a single snapshot of the directory registry. A
// default directory needs a name only when another login exists.
func (m *Manager) UsageAccounts() ([]Account, error) {
	r, err := m.load()
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, adapter := range Adapters() {
		if !adapter.Supports(PlacementDir) {
			continue
		}
		accounts := r.accounts(adapter.Name)
		if len(accounts) < 2 && accounts[0].Nickname == DefaultID {
			continue
		}
		accounts[0].Dir = filepath.Clean(adapter.DefaultDir(m.machine.Home))
		out = append(out, accounts...)
	}
	return out, nil
}

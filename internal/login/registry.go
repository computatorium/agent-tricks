package login

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/failure"
	"agenttricks/internal/filelock"
)

// DefaultID is the harness's own account: its default directory and login.
// It exists without being added.
const DefaultID = "default"

// Account is one login of one harness. It holds no secret.
type Account struct {
	Harness  string `json:"harness"`
	ID       string `json:"id"`       // fixed at add; names the directory and the parked entry
	Nickname string `json:"nickname"` // what the user calls it; changed by Rename
	// Dir is the account directory, absolute and clean: exactly the value
	// the launcher gives the harness's variable. "" for the default account
	// and for harnesses without directories.
	Dir     string    `json:"dir,omitempty"`
	Adopted bool      `json:"adopted,omitempty"` // Dir was the user's before ax; never deleted
	Parked  bool      `json:"parked,omitempty"`  // the login waits in ax's secure-store entry
	Added   time.Time `json:"added,omitzero"`
}

// Default reports whether a is the harness's own account.
func (a Account) Default() bool { return a.ID == DefaultID }

// Registry is every account and which one each place uses. It is stored as
// JSON in ax's config directory and never holds a secret.
type Registry struct {
	Version  int       `json:"version"`
	Accounts []Account `json:"accounts,omitempty"`
	// Current is the account chosen globally, by harness.
	Current map[string]string `json:"current,omitempty"`
	// Projects binds a resolved project directory to an account, by harness.
	Projects map[string]map[string]string `json:"projects,omitempty"`
	// Everywhere is the account whose login is in the harness's default
	// place, by harness. Absent means the default account's own.
	Everywhere map[string]string `json:"everywhere,omitempty"`
}

const registryVersion = 1

// find returns the account a harness's name refers to: its id, else its
// nickname ignoring case, else the name its launcher carries (claude-work-mail
// for "Work Mail"). The default account is found even when the registry does
// not hold it.
func (r *Registry) find(harness, name string) (Account, bool) {
	name = strings.TrimSpace(name)
	lower := strings.ToLower(name)
	for _, match := range []func(Account) bool{
		func(a Account) bool { return a.ID == lower },
		func(a Account) bool { return strings.EqualFold(a.Nickname, name) },
		func(a Account) bool { return !a.Default() && shimSuffix(a) == lower },
	} {
		for _, a := range r.Accounts {
			if a.Harness == harness && match(a) {
				return a, true
			}
		}
	}
	if strings.EqualFold(name, DefaultID) {
		return Account{Harness: harness, ID: DefaultID, Nickname: DefaultID}, true
	}
	return Account{}, false
}

// accounts lists a harness's accounts, the default first.
func (r *Registry) accounts(harness string) []Account {
	def, _ := r.find(harness, DefaultID) // the default is always found
	list := []Account{def}
	for _, a := range r.Accounts {
		if a.Harness == harness && !a.Default() {
			list = append(list, a)
		}
	}
	return list
}

// names lists what a harness's accounts can be called, for suggestions.
func (r *Registry) names(harness string) []string {
	var names []string
	for _, a := range r.accounts(harness) {
		names = append(names, a.ID)
		if a.Nickname != a.ID {
			names = append(names, a.Nickname)
		}
	}
	return names
}

// put replaces the account with a's id, or adds it.
func (r *Registry) put(a Account) {
	for i := range r.Accounts {
		if r.Accounts[i].Harness == a.Harness && r.Accounts[i].ID == a.ID {
			r.Accounts[i] = a
			return
		}
	}
	r.Accounts = append(r.Accounts, a)
}

// drop removes an account and every choice that names it.
func (r *Registry) drop(harness, id string) {
	r.Accounts = slices.DeleteFunc(r.Accounts, func(a Account) bool { return a.Harness == harness && a.ID == id })
	if r.Current[harness] == id {
		delete(r.Current, harness)
	}
	for dir, bound := range r.Projects {
		if bound[harness] == id {
			delete(bound, harness)
		}
		if len(bound) == 0 {
			delete(r.Projects, dir)
		}
	}
}

// occupant is the account whose login is in the harness's default place.
func (r *Registry) occupant(harness string) string {
	if id := r.Everywhere[harness]; id != "" {
		return id
	}
	return DefaultID
}

// away reports whether account's login is where no harness command reaches
// it: parked in ax's secure-store entry, or, for the default account, put
// aside while another account's login is in the default place. Signing in,
// out or launching there would act on another login.
func (r *Registry) away(account Account) bool {
	return account.Parked || account.Default() && r.occupant(account.Harness) != DefaultID
}

// awayFailure refuses to act on an account that is away; switching
// everywhere brings its login back where the harness finds it.
func (r *Registry) awayFailure(a Adapter, account Account, doing string) error {
	why := account.Nickname + "'s login is parked in ax's secure-store entry"
	if !account.Parked {
		occupant, _ := r.find(a.Name, r.occupant(a.Name)) // the occupant is registered
		why = "the default " + a.DisplayName() + " login is " + occupant.Nickname + "'s now"
	}
	return failure.New("cannot "+doing+" "+account.Nickname, why).Wrapping(errAway).WithHint("%s", a.bringBack(account.ID))
}

// errAway marks the refusal to act on an account whose login is away.
var errAway = errors.New("the account's login is away")

// bringBack is the command that puts an account's login in the default place.
func (a Adapter) bringBack(id string) string {
	if !a.Supports(PlacementDir) {
		return "ax account use " + a.Name + " " + id
	}
	return "ax account use " + a.Name + " " + id + " --everywhere"
}

func (r *Registry) setOccupant(harness, id string) {
	if id == DefaultID {
		delete(r.Everywhere, harness)
		return
	}
	if r.Everywhere == nil {
		r.Everywhere = map[string]string{}
	}
	r.Everywhere[harness] = id
}

// unknownAccount is a name that is no account of the harness.
func (r *Registry) unknownAccount(a Adapter, name string) error {
	e := failure.New(fmt.Sprintf("unknown %s account %q", a.DisplayName(), name), "the accounts are "+strings.Join(r.names(a.Name), ", ")).Misuse()
	if near := failure.Nearest(name, r.names(a.Name)); near != "" {
		return e.WithHint("ax account use %s %s", a.Name, near)
	}
	return e.WithHint("ax account list %s", a.Name)
}

// clone is a deep copy of the registry.
func (r *Registry) clone() (*Registry, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("copy the account registry: %w", err)
	}
	var copied Registry
	if err := json.Unmarshal(data, &copied); err != nil {
		return nil, fmt.Errorf("copy the account registry: %w", err)
	}
	return &copied, nil
}

// registryFile is where the registry lives.
func (m *Manager) registryFile() string { return filepath.Join(m.configDir, dirs.AccountsFile) }

// load reads the registry; a missing file is an empty registry.
func (m *Manager) load() (*Registry, error) {
	path := m.registryFile()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Registry{Version: registryVersion}, nil
	}
	if err != nil {
		return nil, failure.File("read the account registry", path, err)
	}
	var r Registry
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, failure.New("cannot read the account registry", path+" is not valid JSON: "+err.Error()).Wrapping(err).
			WithHint("fix or delete %s; account directories are kept either way", path)
	}
	if r.Version > registryVersion {
		return nil, failure.Newf("cannot read the account registry", "%s was written by a newer ax (version %d)", path, r.Version).
			WithHint("update ax")
	}
	return &r, nil
}

// update reads, changes and writes the registry under its lock, so two ax
// processes never lose each other's change.
func (m *Manager) update(change func(*Registry) error) error {
	unlock, err := m.lock(m.configDir, "accounts.lock")
	if err != nil {
		return err
	}
	defer unlock()
	r, err := m.load()
	if err != nil {
		return err
	}
	if err := change(r); err != nil {
		return err
	}
	r.Version = registryVersion
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the account registry: %w", err)
	}
	if err := writeAtomic(m.registryFile(), append(data, '\n'), 0o600); err != nil {
		return failure.File("write the account registry", m.registryFile(), err)
	}
	return nil
}

// lock takes the named lock file in dir and returns its release.
func (m *Manager) lock(dir, name string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, failure.File("lock the account registry", dir, err)
	}
	f, err := filelock.Acquire(filepath.Join(dir, name))
	if err != nil {
		return nil, failure.File("lock the account registry", filepath.Join(dir, name), err)
	}
	return func() { _ = f.Close() }, nil // closing releases the lock; nothing to do if it fails
}

// writeAtomic writes data to a temporary file beside path, then renames it.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".ax-stage-*")
	if err != nil {
		return err
	}
	_, writeErr := temp.Write(data)
	err = errors.Join(writeErr, temp.Chmod(mode), temp.Sync(), temp.Close())
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	return nil
}

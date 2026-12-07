package login

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"agenttricks/internal/failure"
)

// AddRequest is what Add needs.
type AddRequest struct {
	Harness string
	Name    string   // the nickname; the fixed id is made from it
	Adopt   string   // an existing directory to register instead of making one
	Share   []string // shared parts to link; nil means the table's defaults
}

// Added is what Add made. Signing in is the caller's next step.
type Added struct {
	Account  Account           `json:"account"`
	Links    []Link            `json:"links,omitempty"`
	Skipped  []string          `json:"skipped,omitempty"` // shared parts the default directory does not have yet
	Warnings []string          `json:"warnings,omitempty"`
	Login    []string          `json:"login,omitempty"` // argv that signs the account in; nil when the harness has none
	Env      map[string]string `json:"env,omitempty"`   // what Login needs in its environment
}

// accountID makes the fixed id of a nickname: lower case letters, digits,
// dots, dashes and underscores, as safe in a directory name as in a key.
func accountID(nickname string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(nickname)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	id := strings.Trim(b.String(), "-.")
	if id == "" || strings.Trim(id, "-_.") == "" {
		return "", failure.New("cannot add an account named "+quoted(nickname), "a name needs a letter or a digit").Misuse().
			WithHint("ax account add work")
	}
	if id == DefaultID {
		return "", failure.New("cannot add an account named "+quoted(nickname), "default is the harness's own account").Misuse().
			WithHint("ax account rename default NEW")
	}
	return id, nil
}

func quoted(text string) string { return `"` + text + `"` }

// taken reports whether a nickname or id already names an account.
func (r *Registry) taken(harness, id, nickname string) bool {
	_, byID := r.find(harness, id)
	_, byName := r.find(harness, nickname)
	return byID || byName
}

func nameTaken(a Adapter, nickname string) error {
	return failure.Newf("cannot add "+quoted(nickname), "%s already has an account by that name", a.DisplayName()).Misuse().
		WithHint("ax account list %s", a.Name)
}

// Add makes an account: its directory with the shared parts linked and a
// receipt, or for a harness with one login per computer, an empty default
// place with the current login parked. It does not sign in.
func (m *Manager) Add(ctx context.Context, req AddRequest) (Added, error) {
	a, err := Lookup(req.Harness)
	if err != nil {
		return Added{}, err
	}
	nickname := strings.TrimSpace(req.Name)
	id, err := accountID(nickname)
	if err != nil {
		return Added{}, err
	}
	r, err := m.load()
	if err != nil {
		return Added{}, err
	}
	if r.taken(a.Name, id, nickname) {
		return Added{}, nameTaken(a, nickname)
	}
	account := Account{Harness: a.Name, ID: id, Nickname: nickname, Added: m.now().UTC()}
	switch {
	case !a.Supports(PlacementDir):
		return m.addSlot(ctx, a, account)
	case req.Adopt != "":
		return m.adopt(a, account, req.Adopt)
	}
	shares, err := sharesFor(a, req.Share)
	if err != nil {
		return Added{}, err
	}
	dir := filepath.Clean(a.AccountDir(m.machine.Home, id))
	receipt, skipped, warnings, err := m.layout(a, id, dir, shares)
	if err == nil {
		account.Dir = dir
		err = m.register(a, account)
	}
	if err != nil {
		if receipt.Dir != "" {
			err = errors.Join(err, m.unlayout(receipt, false))
		}
		return Added{}, err
	}
	return Added{Account: account, Links: receipt.Links, Skipped: skipped, Warnings: warnings,
		Login: a.Login, Env: map[string]string{a.Env: dir}}, nil
}

// register adds an account unless another process took its name meanwhile.
func (m *Manager) register(a Adapter, account Account) error {
	return m.update(func(r *Registry) error {
		if r.taken(a.Name, account.ID, account.Nickname) {
			return nameTaken(a, account.Nickname)
		}
		if account.Dir != "" {
			if sameFile(account.Dir, a.DefaultDir(m.machine.Home)) {
				return failure.New("cannot register "+account.Nickname, "directory belongs to the default account").Misuse()
			}
			if owner := m.byDir(a, r, account.Dir); owner.ID != "" {
				return failure.New("cannot register "+account.Nickname, "directory belongs to "+owner.Nickname).Misuse()
			}
		}
		r.put(account)
		return nil
	})
}

// adopt registers a directory the user already has. ax changes nothing in
// it and never deletes it.
func (m *Manager) adopt(a Adapter, account Account, dir string) (Added, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Added{}, failure.File("adopt an account directory", dir, err)
	}
	abs = filepath.Clean(abs)
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("not a directory")
		}
		return Added{}, failure.File("adopt an account directory", abs, err)
	}
	if def := a.DefaultDir(m.machine.Home); abs == filepath.Clean(def) || sameFile(abs, def) {
		return Added{}, failure.New("cannot adopt "+abs, "it is the default "+a.DisplayName()+" directory, which is the default account").Misuse().
			WithHint("ax account rename %s default %s", a.Name, account.Nickname)
	}
	r, err := m.load()
	if err != nil {
		return Added{}, err
	}
	if owner := m.byDir(a, r, abs); owner.ID != "" {
		return Added{}, failure.New("cannot adopt "+abs, "it is already the account "+owner.Nickname).Misuse().
			WithHint("ax account rename %s %s %s", a.Name, owner.ID, account.Nickname)
	}
	account.Dir, account.Adopted = abs, true
	if err := m.register(a, account); err != nil {
		return Added{}, err
	}
	return Added{Account: account, Login: a.Login, Env: map[string]string{a.Env: abs}}, nil
}

// addSlot registers an account of a harness with one login per computer
// and empties the default place for it, parking the login that was there.
func (m *Manager) addSlot(ctx context.Context, a Adapter, account Account) (Added, error) {
	if err := m.register(a, account); err != nil {
		return Added{}, err
	}
	if err := m.swap(ctx, a, account.ID, true); err != nil {
		if _, statErr := os.Stat(m.journalFile(a.Name)); statErr == nil {
			return Added{}, err // a switch is half done; recovery finishes it and needs the account
		}
		return Added{}, errors.Join(err, m.update(func(r *Registry) error { r.drop(a.Name, account.ID); return nil }))
	}
	return Added{Account: account, Login: a.Login}, nil
}

// Rename gives an account a new nickname. Its id, directory and stored
// login do not change.
func (m *Manager) Rename(harness, name, nickname string) (Account, error) {
	a, err := Lookup(harness)
	if err != nil {
		return Account{}, err
	}
	nickname = strings.TrimSpace(nickname)
	if nickname == "" {
		return Account{}, failure.New("cannot rename "+quoted(name), "the new name is empty").Misuse().
			WithHint("ax account rename %s %s NEW", a.Name, name)
	}
	var result Account
	err = m.update(func(r *Registry) error {
		account, ok := r.find(a.Name, name)
		if !ok {
			return r.unknownAccount(a, name)
		}
		if other, ok := r.find(a.Name, nickname); ok && other.ID != account.ID {
			return nameTaken(a, nickname)
		}
		renamed := account
		renamed.Nickname = nickname
		if other := r.launcherClash(renamed); other.ID != "" {
			return failure.Newf("cannot rename "+account.Nickname+" to "+quoted(nickname), "its launcher %s-%s would be %s's", a.Binary(), shimSuffix(renamed), other.Nickname).Misuse().
				WithHint("ax account rename %s %s NEW", a.Name, account.ID)
		}
		r.put(renamed)
		result = renamed
		return nil
	})
	return result, err
}

// launcherClash is the other account whose launcher name, or id, would be
// account's launcher name: two launchers cannot share one file.
func (r *Registry) launcherClash(account Account) Account {
	if account.Default() {
		return Account{} // the default account has no launcher of its own
	}
	suffix := shimSuffix(account)
	for _, other := range r.Accounts {
		if other.Harness == account.Harness && other.ID != account.ID && !other.Default() && (other.ID == suffix || shimSuffix(other) == suffix) {
			return other
		}
	}
	return Account{}
}

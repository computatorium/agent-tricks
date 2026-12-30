package login

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"agenttricks/internal/enum"
	"agenttricks/internal/failure"
)

// Scope is where Use makes an account the current one.
type Scope string

const (
	ScopeGlobal     Scope = "global"     // every new session of the harness
	ScopeProject    Scope = "project"    // sessions started in the project
	ScopeShell      Scope = "shell"      // sessions started from this shell
	ScopeEverywhere Scope = "everywhere" // the default login too, for IDE extensions and apps
)

// Scopes lists every Scope.
func Scopes() []Scope { return []Scope{ScopeGlobal, ScopeProject, ScopeShell, ScopeEverywhere} }

// ParseScope parses a Scope name.
func ParseScope(text string) (Scope, error) { return enum.Parse("account scope", text, Scopes()) }

// Source is why an account is the one a launch uses, highest first.
type Source string

const (
	SourcePassthrough Source = "passthrough" // the user set the harness's variable; ax leaves it alone
	SourceShell       Source = "shell"       // AX_ACCOUNT_<HARNESS> in the environment
	SourceProject     Source = "project"     // bound to the project directory
	SourceGlobal      Source = "global"      // chosen with ax account use
	SourceDefault     Source = "default"     // nothing chosen: the harness's own account
)

// Sources lists every Source, highest precedence first.
func Sources() []Source {
	return []Source{SourcePassthrough, SourceShell, SourceProject, SourceGlobal, SourceDefault}
}

// ParseSource parses a Source name.
func ParseSource(text string) (Source, error) { return enum.Parse("account source", text, Sources()) }

// Choice is the account a launch uses and why.
type Choice struct {
	Account Account `json:"account"`
	Source  Source  `json:"source"`
	// Dir is the directory the harness will use: the passed-through value,
	// the account's directory, or "" for the default one.
	Dir string `json:"dir,omitempty"`
}

// ShellVariable is the variable that chooses a harness's account for one
// shell: AX_ACCOUNT_CLAUDE.
func ShellVariable(harness string) string {
	return "AX_ACCOUNT_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(harness))
}

// Current is the account a launch of the harness here would use. The order
// is: a variable the user set, the shell, the project, the global choice,
// the default.
func (m *Manager) Current(harness string) (Choice, error) {
	a, err := Lookup(harness)
	if err != nil {
		return Choice{}, err
	}
	r, err := m.load()
	if err != nil {
		return Choice{}, err
	}
	return m.choose(a, r)
}

func (m *Manager) choose(a Adapter, r *Registry) (Choice, error) {
	if a.Env != "" {
		if raw := m.env(a.Env); raw != "" {
			return Choice{Account: m.byDir(a, r, raw), Source: SourcePassthrough, Dir: raw}, nil
		}
	}
	if name := strings.TrimSpace(m.env(ShellVariable(a.Name))); name != "" {
		account, ok := r.find(a.Name, name)
		if !ok {
			return Choice{}, failure.New("cannot choose a "+a.DisplayName()+" account", ShellVariable(a.Name)+"="+name+" names no account").
				WithHint("ax account list %s", a.Name)
		}
		return m.chosen(a, r, account, SourceShell, a.launching())
	}
	if id := m.projectChoice(r, a.Name); id != "" {
		if account, ok := r.find(a.Name, id); ok {
			return m.chosen(a, r, account, SourceProject, a.launching())
		}
	}
	if id := r.Current[a.Name]; id != "" {
		if account, ok := r.find(a.Name, id); ok {
			return m.chosen(a, r, account, SourceGlobal, a.launching())
		}
	}
	def, _ := r.find(a.Name, DefaultID) // the default is always found
	return Choice{Account: def, Source: SourceDefault}, nil
}

// chosen is the Choice for an account. An account whose login is in the
// default place runs in the default directory, where the harness finds it.
// An account whose login is away cannot be chosen: the harness would start
// with another account's login, or none. doing words the refusal.
func (m *Manager) chosen(a Adapter, r *Registry, account Account, source Source, doing string) (Choice, error) {
	if r.away(account) {
		return Choice{}, r.awayFailure(a, account, doing)
	}
	c := Choice{Account: account, Source: source}
	if account.Dir != "" && r.occupant(a.Name) != account.ID {
		c.Dir = account.Dir
	}
	return c, nil
}

// byDir names the registered account whose directory dir is, if any.
func (m *Manager) byDir(a Adapter, r *Registry, dir string) Account {
	clean := filepath.Clean(dir)
	for _, account := range r.accounts(a.Name) {
		if account.Dir != "" && (filepath.Clean(account.Dir) == clean || sameFile(account.Dir, clean)) {
			return account
		}
	}
	return Account{Harness: a.Name, Dir: dir}
}

// projectDir is the resolved project directory.
func (m *Manager) projectDir() string {
	dir := m.project
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return ""
		}
		dir = wd
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return dir
}

// projectChoice is the account bound to the project directory or the
// nearest directory above it.
func (m *Manager) projectChoice(r *Registry, harness string) string {
	if len(r.Projects) == 0 {
		return ""
	}
	for dir := m.projectDir(); dir != ""; {
		if id := r.Projects[dir][harness]; id != "" {
			return id
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// Env is what the launcher changes in the harness's environment: variables
// to set and variables to remove. A variable the user set passes through
// untouched; the default account removes it, because the harness files the
// default login under the variable's absence. A registry that cannot be read
// changes nothing, so the harness still starts.
func (m *Manager) Env(harness string) (set map[string]string, unset []string) {
	a, err := Lookup(harness)
	if err != nil || a.Env == "" {
		return nil, nil
	}
	set, unset, _ = m.chosenEnv(a) // an error starts the harness unchanged; Current reports it
	return set, unset
}

// chosenEnv is Env with the one error a launch must stop for: the chosen
// account's login is away, so the harness would start as another account.
// Anything else (an unreadable registry, an unknown shell choice) changes
// nothing, so the harness still starts; Status and Current report it.
func (m *Manager) chosenEnv(a Adapter) (set map[string]string, unset []string, err error) {
	if m.env(a.Env) != "" {
		return nil, nil, nil
	}
	r, err := m.load()
	if err != nil {
		return nil, nil, nil
	}
	choice, err := m.choose(a, r)
	if errors.Is(err, errAway) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, nil
	}
	set, unset = envFor(a, choice.Dir)
	return set, unset, nil
}

// envFor is the environment change that gives the harness the account
// directory dir; "" is the default account, which is the variable's absence.
func envFor(a Adapter, dir string) (set map[string]string, unset []string) {
	if dir == "" {
		return nil, []string{a.Env}
	}
	return map[string]string{a.Env: dir}, nil
}

// Used is what Use did.
type Used struct {
	Account Account `json:"account"`
	Scope   Scope   `json:"scope"`
	// Variable and Value are the shell assignment for ScopeShell, which ax
	// cannot make in the user's shell itself.
	Variable string `json:"variable,omitempty"`
	Value    string `json:"value,omitempty"`
	Project  string `json:"project,omitempty"` // the bound directory for ScopeProject
	Swapped  bool   `json:"swapped,omitempty"` // the default login was switched
}

// CheckLaunchSwitch reports whether an account can be selected without
// changing the harness's machine-wide login.
func CheckLaunchSwitch(harness, name string) error {
	a, err := Lookup(harness)
	if err != nil {
		return err
	}
	if a.Supports(PlacementDir) {
		return nil
	}
	return failure.Newf("cannot switch account for new launches", "%s has one login per computer", a.DisplayName()).
		WithHint("ax account use %s %s --everywhere", a.Name, name).Misuse()
}

// UseForLaunch selects a listed account under the registry lock. A stale
// dashboard must never resolve an old ID as another account's nickname or
// change a machine-wide login.
func (m *Manager) UseForLaunch(ctx context.Context, expected Account) error {
	if err := CheckLaunchSwitch(expected.Harness, expected.ID); err != nil {
		return err
	}
	adapter, err := Lookup(expected.Harness)
	if err != nil {
		return err
	}
	return m.update(func(r *Registry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		found, ok := r.find(adapter.Name, expected.ID)
		if !ok || found.ID != expected.ID || found.Dir != expected.Dir || !found.Added.Equal(expected.Added) {
			return failure.New("switch account", "the selected login has changed").Misuse().
				WithHint("refresh the dashboard and choose an account again")
		}
		if r.away(found) {
			return r.awayFailure(adapter, found, "use")
		}
		r.selectGlobal(found)
		return nil
	})
}

func (r *Registry) selectGlobal(account Account) {
	if r.Current == nil {
		r.Current = map[string]string{}
	}
	r.Current[account.Harness] = account.ID
}

// Use makes an account the current one in a scope. ScopeEverywhere also
// moves its login into the harness's default place; a harness with only
// that place switches there for every scope it supports.
func (m *Manager) Use(ctx context.Context, harness, name string, scope Scope) (Used, error) {
	a, err := Lookup(harness)
	if err != nil {
		return Used{}, err
	}
	r, err := m.load()
	if err != nil {
		return Used{}, err
	}
	account, ok := r.find(a.Name, name)
	if !ok {
		return Used{}, r.unknownAccount(a, name)
	}
	slotOnly := !a.Supports(PlacementDir)
	if slotOnly && (scope == ScopeProject || scope == ScopeShell) {
		return Used{}, failure.Newf("cannot use "+account.Nickname+" for one "+string(scope), "%s has one login per computer", a.DisplayName()).
			WithHint("ax account use %s %s", a.Name, account.ID)
	}
	swapping := scope == ScopeEverywhere || slotOnly
	if !swapping && r.away(account) {
		return Used{}, r.awayFailure(a, account, "use")
	}
	used := Used{Account: account, Scope: scope}
	switch {
	case scope == ScopeShell:
		used.Variable, used.Value = ShellVariable(a.Name), account.ID
		return used, nil
	case swapping:
		// The default account, and any Antigravity account, may have no
		// login: the default place is then left empty to sign in there.
		if err := m.swap(ctx, a, account.ID, account.Default() || slotOnly); err != nil {
			return Used{}, err
		}
		used.Swapped = true
	}
	project := m.projectDir()
	err = m.update(func(r *Registry) error {
		if scope == ScopeProject {
			if r.Projects == nil {
				r.Projects = map[string]map[string]string{}
			}
			if r.Projects[project] == nil {
				r.Projects[project] = map[string]string{}
			}
			r.Projects[project][a.Name] = account.ID
			return nil
		}
		r.selectGlobal(account)
		return nil
	})
	if scope == ScopeProject {
		used.Project = project
	}
	return used, err
}

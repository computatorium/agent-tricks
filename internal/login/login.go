// Package login manages several logins per harness (CLAUDE.md R17): an
// account registry with no secrets, one directory per account with the
// shared parts linked, selection for the launcher, and a journaled swap of
// the default login through the OS secure store. The harness facts are the
// table in table.go; nothing else here names a harness.
package login

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/process"
	"agenttricks/internal/secret"
)

// Runner runs a command and returns its standard output. It only probes
// for running harnesses, so it never carries a secret.
type Runner func(ctx context.Context, argv []string) ([]byte, error)

// Options configure a Manager. Everything that touches the machine is
// injectable so tests need no real home, keychain or processes.
type Options struct {
	Home      string                      // "" means the user's home directory
	GOOS      string                      // "" means runtime.GOOS
	User      string                      // login name; "" means $USER or the OS account
	Lookup    func(string) (string, bool) // environment; nil means os.LookupEnv
	ConfigDir string                      // where the registry lives; "" means dirs.Config()
	StateDir  string                      // receipts and journals; "" means the accounts state area
	ShimDir   string                      // where the PATH launchers live; "" means the shims state area
	Project   string                      // the project directory for project choices; "" means the working directory
	Store     secret.Store                // nil means secret.System on first use
	Run       Runner                      // nil means a deadline-bound internal/process runner
	Now       func() time.Time            // nil means time.Now
	// Offline skips credential reads for account labels and forbids switches
	// that move credentials, as R13's --offline promises.
	Offline bool
}

// Manager answers every account question. Build one with New.
type Manager struct {
	machine   Machine
	configDir string
	stateDir  string
	shimDir   string
	project   string
	run       Runner
	links     linker
	now       func() time.Time
	offline   bool

	storeOnce sync.Once
	store     secret.Store
	storeErr  error

	// crash, when set, is consulted at each swap step; tests return an error
	// to stop a swap there as a crash would.
	crash func(point string) error
}

// New builds a Manager. It reads nothing until asked.
func New(o Options) (*Manager, error) {
	m := &Manager{project: o.Project, run: o.Run, now: o.Now, store: o.Store, configDir: o.ConfigDir, stateDir: o.StateDir, links: systemLinker(), offline: o.Offline}
	m.machine = Machine{Home: o.Home, GOOS: o.GOOS, User: o.User, Lookup: o.Lookup}
	if m.machine.Lookup == nil {
		m.machine.Lookup = os.LookupEnv
	}
	if m.machine.GOOS == "" {
		m.machine.GOOS = runtime.GOOS
	}
	if m.machine.Home == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		m.machine.Home = home
	}
	if m.machine.User == "" {
		m.machine.User = loginName(m.machine.Lookup)
	}
	if m.configDir == "" {
		dir, err := dirs.Config()
		if err != nil {
			return nil, err
		}
		m.configDir = dir
	}
	if m.stateDir == "" {
		dir, err := dirs.StateOf(dirs.Accounts)
		if err != nil {
			return nil, err
		}
		m.stateDir = dir
	}
	if m.shimDir = o.ShimDir; m.shimDir == "" {
		dir, err := ShimDir()
		if err != nil {
			return nil, err
		}
		m.shimDir = dir
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.run == nil {
		m.run = probe
	}
	if o.Store != nil {
		m.storeOnce.Do(func() {})
	}
	return m, nil
}

// loginName is the name Claude Code reads: $USER, else the OS account.
func loginName(lookup func(string) (string, bool)) string {
	if name, ok := lookup("USER"); ok && name != "" {
		return name
	}
	if u, err := user.Current(); err == nil {
		return filepath.Base(u.Username) // Windows gives DOMAIN\name
	}
	return ""
}

// probeDeadline bounds one process listing.
const probeDeadline = 3 * time.Second

func probe(ctx context.Context, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, probeDeadline)
	defer cancel()
	return process.Output(ctx, process.Command(ctx, argv[0], argv[1:]...))
}

// secureStore is the OS secure store, opened on first use so commands that
// need none never touch it.
func (m *Manager) secureStore() (secret.Store, error) {
	m.storeOnce.Do(func() { m.store, m.storeErr = secret.System(nil) })
	return m.store, m.storeErr
}

// Machine is the facts this Manager reads locations from.
func (m *Manager) Machine() Machine { return m.machine }

// env reads one variable; unset and empty are the same.
func (m *Manager) env(name string) string {
	value, ok := m.machine.Lookup(name)
	if !ok {
		return ""
	}
	return value
}

// ParkedKey is ax's own secure-store entry for an account's parked login.
func ParkedKey(harness, id string) secret.Key {
	return secret.Key{Service: secret.OwnService, Account: harness + "/" + id}
}

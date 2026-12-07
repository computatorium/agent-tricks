package login

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"agenttricks/internal/dirs"
	"agenttricks/internal/failure"
)

// ShimDir is where the launchers live: the shims area of ax's state
// directory. It holds only links to the ax program.
func ShimDir() (string, error) { return dirs.StateOf(dirs.Shims) }

// ShimDir is where this Manager's launchers live.
func (m *Manager) ShimDir() string { return m.shimDir }

// shimReceipt records every launcher ax made, so removal deletes those and
// nothing else.
type shimReceipt struct {
	Version int      `json:"version"`
	Dir     string   `json:"dir"`
	Target  string   `json:"target"` // the ax program the launchers link to
	Names   []string `json:"names"`  // file names inside Dir
}

func (m *Manager) shimReceiptFile() string { return filepath.Join(m.stateDir, "shims.json") }

func (m *Manager) loadShimReceipt() (shimReceipt, error) {
	path := m.shimReceiptFile()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return shimReceipt{Version: 1, Dir: m.shimDir}, nil
	}
	if err != nil {
		return shimReceipt{}, failure.File("read the launcher receipt", path, err)
	}
	var r shimReceipt
	if err := json.Unmarshal(data, &r); err != nil {
		return shimReceipt{}, failure.New("cannot read the launcher receipt", path+" is not valid JSON").Wrapping(err).
			WithHint("delete %s, then run ax account status", path)
	}
	return r, nil
}

func (m *Manager) saveShimReceipt(r shimReceipt) error {
	slices.Sort(r.Names)
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(m.shimReceiptFile(), append(data, '\n'), 0o600); err != nil {
		return failure.File("write the launcher receipt", m.shimReceiptFile(), err)
	}
	return nil
}

// Shim is one launcher: a program name on PATH that starts ax in its place.
type Shim struct {
	Name    string `json:"name"`              // the file name inside the launcher directory
	Harness string `json:"harness"`           // the harness it starts
	Account string `json:"account,omitempty"` // the account it forces; "" lets the usual choice decide
}

const windowsGOOS = "windows"

// wantedShims lists the launchers the registry calls for: one per harness
// that has a directory variable, and one per account of such a harness.
func (m *Manager) wantedShims() ([]Shim, error) {
	r, err := m.load()
	if err != nil {
		return nil, err
	}
	var shims []Shim
	for _, a := range Adapters() {
		if a.Env == "" {
			continue
		}
		shims = append(shims, Shim{Name: m.fileName(a.Binary()), Harness: a.Name})
		for _, account := range r.accounts(a.Name) {
			if !account.Default() {
				shims = append(shims, Shim{Name: m.fileName(a.Binary() + "-" + shimSuffix(account)), Harness: a.Name, Account: account.ID})
			}
		}
	}
	return shims, nil
}

// shimSuffix is how a nickname reads in a program name: the same safe
// characters an id has. A nickname that leaves none falls back to the id.
func shimSuffix(account Account) string {
	if id, err := accountID(account.Nickname); err == nil {
		return id
	}
	return account.ID
}

func (m *Manager) fileName(program string) string {
	if m.machine.GOOS == windowsGOOS {
		return program + ".exe"
	}
	return program
}

// ShimSync is what SyncShims did.
type ShimSync struct {
	Dir       string   `json:"dir"`
	Created   []string `json:"created,omitempty"`
	Refreshed []string `json:"refreshed,omitempty"` // existed but pointed elsewhere
	Removed   []string `json:"removed,omitempty"`   // no longer wanted
	Warnings  []string `json:"warnings,omitempty"`
}

// SyncShims makes the launcher directory hold exactly the launchers the
// registry calls for, each linking to the ax program exe: it creates the
// missing ones, refreshes the stale ones and removes the ones no account
// needs. A file there that ax did not make is left alone and reported.
func (m *Manager) SyncShims(exe string) (ShimSync, error) {
	unlock, err := m.lock(m.stateDir, "shims.lock")
	if err != nil {
		return ShimSync{}, err
	}
	defer unlock()
	wanted, err := m.wantedShims()
	if err != nil {
		return ShimSync{}, err
	}
	receipt, err := m.loadShimReceipt()
	if err != nil {
		return ShimSync{}, err
	}
	if err := os.MkdirAll(m.shimDir, 0o700); err != nil {
		return ShimSync{}, failure.File("create the launcher directory", m.shimDir, err)
	}
	done := ShimSync{Dir: m.shimDir}
	owned := map[string]bool{}
	for _, name := range receipt.Names {
		owned[name] = true
	}
	// The receipt names every launcher about to exist before one is made, so
	// a crash in between leaves nothing unrecorded.
	receipt.Dir, receipt.Target = m.shimDir, exe
	for _, shim := range wanted {
		if !slices.Contains(receipt.Names, shim.Name) && !m.occupied(shim.Name) {
			receipt.Names = append(receipt.Names, shim.Name)
		}
	}
	if err := m.saveShimReceipt(receipt); err != nil {
		return done, err
	}
	for _, shim := range wanted {
		if err := m.place(shim, exe, owned[shim.Name], &done); err != nil {
			return done, err
		}
	}
	return done, m.retire(wanted, &receipt, &done)
}

// occupied reports whether a file is already at name in the launcher
// directory.
func (m *Manager) occupied(name string) bool {
	_, err := os.Lstat(filepath.Join(m.shimDir, name))
	return err == nil
}

// place makes one launcher current.
func (m *Manager) place(shim Shim, exe string, owned bool, done *ShimSync) error {
	path := filepath.Join(m.shimDir, shim.Name)
	_, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := makeShim(exe, path); err != nil {
			return m.shimFailure("create", path, exe, err)
		}
		done.Created = append(done.Created, shim.Name)
	case err != nil:
		return failure.File("check a launcher", path, err)
	case shimCurrent(exe, path):
	case !owned:
		done.Warnings = append(done.Warnings, path+" is not an ax launcher, so it was left alone and "+shim.Name+" will not start through ax")
	default:
		if err := os.Remove(path); err != nil {
			return failure.File("refresh a launcher", path, err)
		}
		if err := makeShim(exe, path); err != nil {
			return m.shimFailure("refresh", path, exe, err)
		}
		done.Refreshed = append(done.Refreshed, shim.Name)
	}
	return nil
}

// retire removes launchers the receipt holds that nothing calls for, then
// records what remains.
func (m *Manager) retire(wanted []Shim, receipt *shimReceipt, done *ShimSync) error {
	var keep []string
	for _, name := range receipt.Names {
		if slices.ContainsFunc(wanted, func(s Shim) bool { return s.Name == name }) {
			if m.occupied(name) {
				keep = append(keep, name)
			}
			continue
		}
		if err := os.Remove(filepath.Join(m.shimDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return failure.File("remove a launcher", filepath.Join(m.shimDir, name), err)
		}
		done.Removed = append(done.Removed, name)
	}
	receipt.Names = keep
	return m.saveShimReceipt(*receipt)
}

// RemoveShims deletes every launcher the receipt records, then the launcher
// directory if nothing else is in it, then the receipt. It returns the
// launchers it removed. Uninstall calls it.
func (m *Manager) RemoveShims() ([]string, error) {
	unlock, err := m.lock(m.stateDir, "shims.lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	receipt, err := m.loadShimReceipt()
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, name := range receipt.Names {
		path := filepath.Join(receipt.Dir, name)
		if err := os.Remove(path); err == nil {
			removed = append(removed, name)
		} else if !errors.Is(err, os.ErrNotExist) {
			return removed, failure.File("remove a launcher", path, err)
		}
	}
	// A launcher directory the user put other files in is theirs to keep.
	if entries, err := os.ReadDir(receipt.Dir); err == nil && len(entries) == 0 {
		if err := os.Remove(receipt.Dir); err != nil {
			return removed, failure.File("remove the launcher directory", receipt.Dir, err)
		}
	}
	if err := os.Remove(m.shimReceiptFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return removed, failure.File("remove the launcher receipt", m.shimReceiptFile(), err)
	}
	return removed, nil
}

// shimFailure explains a launcher that could not be made. Windows links the
// ax program itself, which only works on one drive.
func (m *Manager) shimFailure(doing, path, exe string, err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return failure.Unsupported(doing+" a launcher", m.machine.GOOS, "darwin", "linux", "windows").Wrapping(err)
	}
	e := failure.File(doing+" a launcher", path, err)
	if m.machine.GOOS == windowsGOOS {
		return e.WithHint("AX_STATE_DIR=DIR on the drive of %s", exe)
	}
	return e.WithHint("ax account status")
}

// ShimState is how one launcher stands.
type ShimState string

const (
	ShimCurrent ShimState = "current" // links to the running ax
	ShimMissing ShimState = "missing" // wanted, not there
	ShimStale   ShimState = "stale"   // there, pointing at another program
)

// ShimStatus is the state of the launchers against a PATH.
type ShimStatus struct {
	Dir      string               `json:"dir"`
	Shims    map[string]ShimState `json:"shims,omitempty"`    // by name
	OnPath   bool                 `json:"on_path"`            // the launcher directory is on PATH
	Shadowed []string             `json:"shadowed,omitempty"` // harness programs an earlier PATH entry would start instead
}

// Healthy reports whether every wanted launcher is current and first on PATH.
func (s ShimStatus) Healthy() bool {
	if !s.OnPath || len(s.Shadowed) > 0 {
		return false
	}
	for _, state := range s.Shims {
		if state != ShimCurrent {
			return false
		}
	}
	return true
}

// CheckShims reports each wanted launcher against the ax program exe, and
// whether path (the value of PATH) reaches the launcher directory first.
func (m *Manager) CheckShims(exe, path string) (ShimStatus, error) {
	wanted, err := m.wantedShims()
	if err != nil {
		return ShimStatus{}, err
	}
	status := ShimStatus{Dir: m.shimDir, Shims: map[string]ShimState{}}
	for _, shim := range wanted {
		file := filepath.Join(m.shimDir, shim.Name)
		switch {
		case !m.occupied(shim.Name):
			status.Shims[shim.Name] = ShimMissing
		case shimCurrent(exe, file):
			status.Shims[shim.Name] = ShimCurrent
		default:
			status.Shims[shim.Name] = ShimStale
		}
	}
	status.OnPath, status.Shadowed = m.pathReach(path, exe)
	return status, nil
}

// pathReach says whether the launcher directory is on path, and which
// harness programs sit in an earlier directory.
func (m *Manager) pathReach(path, exe string) (onPath bool, shadowed []string) {
	self, _ := os.Stat(exe) // without it a shim cannot be told from a harness, which only risks a false warning
	var before []string
	for _, dir := range filepath.SplitList(path) {
		if dir != "" && filepath.Clean(dir) == filepath.Clean(m.shimDir) {
			onPath = true
			break
		}
		before = append(before, dir)
	}
	if !onPath {
		return false, nil
	}
	for _, a := range Adapters() {
		if a.Env != "" && m.firstIn(before, a.Binary(), self) != "" {
			shadowed = append(shadowed, a.Binary())
		}
	}
	return true, shadowed
}

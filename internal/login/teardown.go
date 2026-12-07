package login

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"agenttricks/internal/failure"
)

// TeardownRequest is what uninstalling asks of ax account. Without Apply it
// only lists what would happen.
type TeardownRequest struct {
	DeleteAccounts bool // also delete the account directories ax made
	Apply          bool
}

// Teardown is what uninstalling removes and keeps. It names places, never
// what is in them.
type Teardown struct {
	Recover   bool        `json:"recover,omitempty"`   // an interrupted switch is finished first
	Restore   []string    `json:"restore,omitempty"`   // harnesses whose default login goes back to the default account
	Logins    []string    `json:"logins,omitempty"`    // stored logins deleted, by place
	Launchers []string    `json:"launchers,omitempty"` // launcher files removed
	Links     []string    `json:"links,omitempty"`     // shared parts unlinked from account directories
	Deleted   []SizedPath `json:"deleted,omitempty"`   // account directories deleted (--delete-accounts)
	Kept      []string    `json:"kept,omitempty"`      // account directories and default logins left, and why
	Registry  string      `json:"registry,omitempty"`  // the registry file removed
	Applied   bool        `json:"applied"`
}

// Empty reports whether ax account holds nothing to tear down.
func (t Teardown) Empty() bool {
	return !t.Recover && len(t.Restore)+len(t.Logins)+len(t.Launchers)+len(t.Links)+len(t.Deleted)+len(t.Kept) == 0 && t.Registry == ""
}

// Teardown undoes everything ax account made, for uninstall. It first
// finishes an interrupted switch, then puts back a default login that ax
// holds while another account's is in the default place, so removing the
// stored entries never loses the login the user started with; if the
// harness is running, the switch refuses and nothing is deleted. Where ax
// holds no login of the default account, the login in place stays. It then
// deletes the logins ax stored, each listed in the plan first, the
// launchers, each account's ax skill, the links and receipts, and the
// registry. Account directories stay unless DeleteAccounts, and a directory
// that was there before ax stays always.
func (m *Manager) Teardown(ctx context.Context, req TeardownRequest) (Teardown, error) {
	pending, err := m.pendingSwitch()
	if err != nil {
		return Teardown{}, err
	}
	if req.Apply && pending {
		if err := m.Recover(ctx); err != nil {
			return Teardown{Recover: true}, err
		}
	}
	// Loaded after recovery, so every choice below sees where each login is.
	r, err := m.load()
	if err != nil {
		return Teardown{}, err
	}
	plan, err := m.planTeardown(ctx, r, req)
	plan.Recover = pending
	if err != nil || !req.Apply {
		return plan, err
	}
	if err := m.restoreDefaults(ctx, r); err != nil {
		return plan, err
	}
	if r, err = m.load(); err != nil { // the switches changed which logins are parked
		return plan, err
	}
	if err := m.eraseParked(ctx, r, plan.Logins); err != nil {
		return plan, err
	}
	if _, err := m.RemoveShims(); err != nil {
		return plan, err
	}
	if err := m.dismantle(r, req.DeleteAccounts); err != nil {
		return plan, err
	}
	if err := m.removeBookkeeping(); err != nil {
		return plan, err
	}
	plan.Applied = true
	return plan, nil
}

// pendingSwitch reports whether a crash interrupted a switch of any harness.
func (m *Manager) pendingSwitch() (bool, error) {
	for _, a := range Adapters() {
		if _, pending, err := m.loadJournal(a.Name); err != nil || pending {
			return pending, err
		}
	}
	return false, nil
}

// planTeardown lists what Teardown would do from the registry and receipts.
func (m *Manager) planTeardown(ctx context.Context, r *Registry, req TeardownRequest) (Teardown, error) {
	var plan Teardown
	outcomes, err := m.outcomes(r)
	if err != nil {
		return plan, err
	}
	for _, outcome := range outcomes {
		m.planLogins(ctx, outcome, &plan)
	}
	for _, account := range r.Accounts {
		receipt, ok, err := m.Receipt(account.Harness, account.ID)
		if err != nil {
			return plan, err
		}
		plan.addAccount(account, receipt, ok, req.DeleteAccounts)
	}
	shims, err := m.loadShimReceipt()
	if err != nil {
		return plan, err
	}
	for _, name := range shims.Names {
		plan.Launchers = append(plan.Launchers, filepath.Join(shims.Dir, name))
	}
	if _, err := os.Stat(m.registryFile()); err == nil {
		plan.Registry = m.registryFile()
	}
	return plan, nil
}

// planLogins adds, for a registry as it will be once any switch is
// finished, which default logins go back, which stay, and every stored login
// that will be deleted.
func (m *Manager) planLogins(ctx context.Context, r *Registry, plan *Teardown) {
	restored := map[string]bool{}
	for _, a := range Adapters() {
		occupantID := r.occupant(a.Name)
		if occupantID == DefaultID {
			continue
		}
		occupant, _ := r.find(a.Name, occupantID) // the occupant is registered
		if def, _ := r.find(a.Name, DefaultID); !def.Parked {
			slot, _ := a.Live(m.machine, "") // a harness that switches has a default place
			plan.Kept = appendNew(plan.Kept, slot.String()+": keeps "+occupant.Nickname+"'s "+a.DisplayName()+
				" login, because ax holds no login of the default account to put back")
			continue
		}
		restored[a.Name] = true
		plan.Restore = appendNew(plan.Restore, a.Name)
		if m.parkedOnRestore(ctx, a, occupant) {
			plan.Logins = appendNew(plan.Logins, Location{Key: ParkedKey(a.Name, occupant.ID)}.String())
		}
	}
	for _, account := range r.Accounts {
		if account.Parked && !(account.Default() && restored[account.Harness]) {
			plan.Logins = appendNew(plan.Logins, Location{Key: ParkedKey(account.Harness, account.ID)}.String())
		}
	}
}

// parkedOnRestore reports whether putting the default login back would park
// the occupant's login in ax's entry, which uninstall then deletes, rather
// than return it to its own directory. It decides as the switch does.
func (m *Manager) parkedOnRestore(ctx context.Context, a Adapter, occupant Account) bool {
	if occupant.Dir == "" {
		return true
	}
	slot, slotErr := a.Live(m.machine, "")
	own, err := a.Live(m.machine, occupant.Dir)
	if err != nil || slotErr != nil || own == slot {
		return true
	}
	taken, err := m.holds(ctx, own)
	return err != nil || taken
}

// outcomes are the registries Teardown may act on once Recover has run. A
// switch that had parked a login is finished; one that had not is undone or
// finished, as the default place decides; and a login found in the default
// place may be parked again. Each way is listed, so the plan names every
// login any of them would delete.
func (m *Manager) outcomes(r *Registry) ([]*Registry, error) {
	out := []*Registry{r}
	for _, a := range Adapters() {
		j, pending, err := m.loadJournal(a.Name)
		if err != nil {
			return nil, err
		}
		if !pending {
			continue
		}
		parks := []Location{j.Park}
		if j.Step == stepStarted {
			parks = append(parks, Location{})
		}
		if j.Step == stepParked && j.Park.Zero() {
			parks = append(parks, Location{Key: ParkedKey(j.Harness, j.From)})
		}
		var next []*Registry
		for _, each := range out {
			if j.Step == stepStarted {
				next = append(next, each)
			}
			for _, park := range parks {
				finished, err := each.clone()
				if err != nil {
					return nil, err
				}
				j.Park = park
				record(finished, j)
				next = append(next, finished)
			}
		}
		out = next
	}
	return out, nil
}

func appendNew(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}

// addAccount lists an account's links and what happens to its directory.
func (t *Teardown) addAccount(account Account, receipt Receipt, hasReceipt, deleteAccounts bool) {
	for _, link := range receipt.Links {
		if link.owned() {
			t.Links = append(t.Links, link.Path)
		}
	}
	switch {
	case account.Dir == "":
	case !hasReceipt || !receipt.CreatedDir || account.Adopted:
		t.Kept = append(t.Kept, account.Dir+": it was there before ax, so it stays with its login")
	case deleteAccounts:
		t.Deleted = append(t.Deleted, SizedPath{Path: account.Dir, Bytes: size(account.Dir)})
	default:
		t.Kept = append(t.Kept, account.Dir+": kept with its login and history; --delete-accounts deletes it")
	}
}

// restoreDefaults moves the default account's login back into the harness's
// default place wherever another account holds it and ax holds the default
// one. The move refuses while the harness runs, which is the right answer:
// uninstalling must not strand the login the user started with. Where ax
// holds no default login the login in place stays, because emptying the
// default place would only delete it.
func (m *Manager) restoreDefaults(ctx context.Context, r *Registry) error {
	for _, a := range Adapters() {
		if r.occupant(a.Name) == DefaultID {
			continue
		}
		if def, _ := r.find(a.Name, DefaultID); !def.Parked {
			continue
		}
		if err := m.swap(ctx, a, DefaultID, false); err != nil {
			return err
		}
	}
	return nil
}

// eraseParked deletes the logins ax stored, which are named by key and never
// read. Only logins the plan listed are deleted; one it did not foresee
// stops the uninstall, so that running it again lists it first.
func (m *Manager) eraseParked(ctx context.Context, r *Registry, planned []string) error {
	var errs []error
	for _, account := range r.Accounts {
		if !account.Parked {
			continue
		}
		place := Location{Key: ParkedKey(account.Harness, account.ID)}
		if !slices.Contains(planned, place.String()) {
			errs = append(errs, failure.New("cannot delete the stored login in "+place.String(), "the uninstall plan did not list it").
				WithHint("ax uninstall --dry-run"))
			continue
		}
		errs = append(errs, m.erase(ctx, place))
	}
	return errors.Join(errs...)
}

// dismantle removes each account's ax skill, which may have reached the
// default directory through a shared link, then its links and receipt, and
// with deleteAccounts the directories ax made.
func (m *Manager) dismantle(r *Registry, deleteAccounts bool) error {
	var errs []error
	for _, account := range r.Accounts {
		if err := removeSkill(account); err != nil {
			errs = append(errs, err)
			continue
		}
		receipt, ok, err := m.Receipt(account.Harness, account.ID)
		if err != nil || !ok {
			errs = append(errs, err)
			continue
		}
		if deleteAccounts && receipt.CreatedDir && !account.Adopted {
			errs = append(errs, m.unlayout(receipt, false))
			continue
		}
		errs = append(errs, m.unlink(receipt))
	}
	return errors.Join(errs...)
}

// unlink removes the links a receipt records and then the receipt, leaving
// the directory and anything the user put in it. A copy is left too: it may
// have been edited.
func (m *Manager) unlink(r Receipt) error {
	for _, link := range r.Links {
		if !link.owned() {
			continue
		}
		if err := os.Remove(link.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return failure.File("remove a shared link", link.Path, err)
		}
	}
	if err := os.Remove(m.receiptFile(r.Harness, r.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return failure.File("remove an account receipt", m.receiptFile(r.Harness, r.ID), err)
	}
	return nil
}

// removeBookkeeping deletes the registry, its lock, and ax's own account
// state: receipts, journals and locks, none of which holds a secret.
func (m *Manager) removeBookkeeping() error {
	var errs []error
	for _, path := range []string{m.registryFile(), filepath.Join(m.configDir, "accounts.lock")} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, failure.File("remove the account registry", path, err))
		}
	}
	if err := os.RemoveAll(m.stateDir); err != nil {
		errs = append(errs, failure.File("remove the account state", m.stateDir, err))
	}
	return errors.Join(errs...)
}

package login

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"

	"agenttricks/internal/failure"
)

// RemoveRequest is what Remove needs. Without Apply it only previews.
type RemoveRequest struct {
	Harness, Name string
	KeepDir       bool // keep the account directory, its login and history
	Apply         bool
}

// SizedPath is a path that removal deletes, with what it holds.
type SizedPath struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// Removal is what Remove deletes and keeps; Applied says it happened.
type Removal struct {
	Account Account     `json:"account"`
	Paths   []SizedPath `json:"paths,omitempty"`
	Logins  []string    `json:"logins,omitempty"`  // logins deleted, by place
	Choices []string    `json:"choices,omitempty"` // choices that named the account and go with it
	Kept    []string    `json:"kept,omitempty"`    // what stays, and why
	Applied bool        `json:"applied"`
}

// Remove previews, or with Apply performs, removing an account.
func (m *Manager) Remove(ctx context.Context, req RemoveRequest) (Removal, error) {
	a, err := Lookup(req.Harness)
	if err != nil {
		return Removal{}, err
	}
	r, err := m.load()
	if err != nil {
		return Removal{}, err
	}
	account, ok := r.find(a.Name, req.Name)
	if !ok {
		return Removal{}, r.unknownAccount(a, req.Name)
	}
	if account.Default() {
		hint := "ax account logout " + a.Name + " " + DefaultID
		if r.away(account) {
			hint = a.bringBack(DefaultID) + ", then " + hint
		}
		return Removal{}, failure.New("cannot remove the default "+a.DisplayName()+" account", "it is the harness's own login").Misuse().
			WithHint("%s", hint)
	}
	if r.occupant(a.Name) == account.ID {
		return Removal{}, failure.New("cannot remove "+account.Nickname, "its login is the default "+a.DisplayName()+" login now").
			WithHint("%s", a.bringBack(DefaultID))
	}
	receipt, hasReceipt, err := m.Receipt(a.Name, account.ID)
	if err != nil {
		return Removal{}, err
	}
	plan := m.removal(ctx, a, r, account, receipt, hasReceipt, req.KeepDir)
	if !req.Apply {
		return plan, nil
	}
	return m.applyRemoval(ctx, a, plan, receipt, hasReceipt, req.KeepDir)
}

// removal lists what removing account touches. A parked login goes back to
// a directory that stays, when nothing is signed in there; otherwise the
// preview says it is deleted.
func (m *Manager) removal(ctx context.Context, a Adapter, r *Registry, account Account, receipt Receipt, hasReceipt, keepDir bool) Removal {
	plan := Removal{Account: account}
	kept := true
	switch {
	case account.Dir == "":
		kept = false
	case keepDir:
		plan.Kept = append(plan.Kept, account.Dir+": kept with its login and history (--keep-dir)")
	case account.Adopted || !hasReceipt || !receipt.CreatedDir:
		plan.Kept = append(plan.Kept, account.Dir+": it was there before ax, so it stays with its login")
	default:
		kept = false
		plan.Paths = append(plan.Paths, SizedPath{Path: account.Dir, Bytes: size(account.Dir)})
		if own, err := a.Live(m.machine, account.Dir); err == nil && own.File == "" && !own.Zero() {
			plan.Logins = append(plan.Logins, own.String())
		}
	}
	if account.Parked {
		parked := Location{Key: ParkedKey(a.Name, account.ID)}
		if own, free := m.homeFor(ctx, a, account); kept && free {
			plan.Kept = append(plan.Kept, parked.String()+": its login goes back to "+own.String())
		} else {
			plan.Logins = append(plan.Logins, parked.String())
		}
	}
	if r.Current[a.Name] == account.ID {
		plan.Choices = append(plan.Choices, "the global choice of "+a.DisplayName()+" account")
	}
	for dir, bound := range r.Projects {
		if bound[a.Name] == account.ID {
			plan.Choices = append(plan.Choices, "the choice for the project "+dir)
		}
	}
	return plan
}

// homeFor is where an account's own login lives in its directory, and
// whether that place is free to take its parked login back.
func (m *Manager) homeFor(ctx context.Context, a Adapter, account Account) (Location, bool) {
	if account.Dir == "" {
		return Location{}, false
	}
	slot, slotErr := a.Live(m.machine, "")
	own, err := a.Live(m.machine, account.Dir)
	if err != nil || slotErr != nil || own == slot {
		return Location{}, false
	}
	taken, err := m.holds(ctx, own)
	return own, err == nil && !taken
}

func (m *Manager) applyRemoval(ctx context.Context, a Adapter, plan Removal, receipt Receipt, hasReceipt, keepDir bool) (Removal, error) {
	account := plan.Account
	if account.Parked {
		parked := Location{Key: ParkedKey(a.Name, account.ID)}
		if !slices.Contains(plan.Logins, parked.String()) {
			if err := m.unpark(ctx, a, account); err != nil {
				return plan, err
			}
		}
		if err := m.erase(ctx, parked); err != nil {
			return plan, err
		}
	}
	if len(plan.Paths) > 0 {
		if own, err := a.Live(m.machine, account.Dir); err == nil && own.File == "" && !own.Zero() {
			if err := m.erase(ctx, own); err != nil {
				return plan, err
			}
		}
	}
	// The skill goes while the links stand, so a file it put into the default
	// directory through one goes with it.
	if err := removeSkill(account); err != nil {
		return plan, err
	}
	if hasReceipt {
		if err := m.unlayout(receipt, keepDir || account.Adopted); err != nil {
			return plan, err
		}
	}
	if err := m.update(func(r *Registry) error { r.drop(a.Name, account.ID); return nil }); err != nil {
		return plan, err
	}
	plan.Applied = true
	return plan, nil
}

// unpark moves a parked login back into its account's directory, which the
// preview found free; one signed in there since is never written over.
func (m *Manager) unpark(ctx context.Context, a Adapter, account Account) error {
	parked := Location{Key: ParkedKey(a.Name, account.ID)}
	s, found, err := m.read(ctx, parked)
	defer s.Wipe()
	if err != nil || !found {
		return err
	}
	own, free := m.homeFor(ctx, a, account)
	if !free {
		return failure.New("cannot keep "+account.Nickname+"'s parked login", own.String()+" holds another login now").
			WithHint("ax account remove %s %s", a.Name, account.ID)
	}
	return m.moveVerified(ctx, own, s, own.Key.Service, "unparked")
}

// size is the bytes under path, not following links into shared parts.
func size(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable entry only makes the preview's size smaller
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	}) // the walk function never fails, so neither does the walk
	return total
}

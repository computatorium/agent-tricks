package login

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"agenttricks/internal/failure"
	"agenttricks/internal/reset"
)

// step is how far a swap has come. The journal records the last one done,
// so a swap stopped by a crash is finished or undone the next time.
type step string

const (
	stepStarted  step = "started"  // nothing has left the default place yet
	stepParked   step = "parked"   // the occupant's login is safe at Park
	stepRestored step = "restored" // the target's login is in the default place
	stepCleared  step = "cleared"  // the target's old copy is gone
)

// journal is one swap in progress. It names places, never their contents.
type journal struct {
	Harness string   `json:"harness"`
	From    string   `json:"from"`   // the account whose login is in the default place
	To      string   `json:"to"`     // the account whose login goes there
	Slot    Location `json:"slot"`   // the default place
	Park    Location `json:"park"`   // where From's login goes; zero when there is none
	Source  Location `json:"source"` // where To's login is; zero leaves the default place empty
	Step    step     `json:"step"`
}

// crashPoints are where tests stop a swap, in order.
var crashPoints = []string{"journaled", "park-written", "parked", "slot-written", "restored", "source-erased", "cleared", "registered"}

func (m *Manager) journalFile(harness string) string {
	return filepath.Join(m.stateDir, "swap-"+harness+".json")
}

func (m *Manager) saveJournal(j journal) error {
	data, err := json.Marshal(j)
	if err != nil {
		return fmt.Errorf("encode the switch journal: %w", err)
	}
	if err := writeAtomic(m.journalFile(j.Harness), data, 0o600); err != nil {
		return failure.File("write the switch journal", m.journalFile(j.Harness), err)
	}
	return nil
}

func (m *Manager) loadJournal(harness string) (journal, bool, error) {
	data, err := os.ReadFile(m.journalFile(harness))
	if errors.Is(err, os.ErrNotExist) {
		return journal{}, false, nil
	}
	if err != nil {
		return journal{}, false, failure.File("read the switch journal", m.journalFile(harness), err)
	}
	var j journal
	if err := json.Unmarshal(data, &j); err != nil {
		return journal{}, false, failure.New("cannot read the switch journal", m.journalFile(harness)+" is not valid JSON").Wrapping(err)
	}
	return j, true, nil
}

// Recover finishes or undoes every switch a crash interrupted. Account
// commands call it first; it does nothing when no switch was interrupted.
func (m *Manager) Recover(ctx context.Context) error {
	var errs []error
	for _, a := range Adapters() {
		if _, pending, err := m.loadJournal(a.Name); err != nil || !pending {
			errs = append(errs, err)
			continue
		}
		unlock, err := m.lock(m.stateDir, "swap-"+a.Name+".lock")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, m.recoverLocked(ctx, a))
		unlock()
	}
	return errors.Join(errs...)
}

// recoverLocked resumes a harness's journal under its swap lock.
func (m *Manager) recoverLocked(ctx context.Context, a Adapter) error {
	j, pending, err := m.loadJournal(a.Name)
	if err != nil || !pending {
		return err
	}
	if m.offline {
		return offlineSwap(a, j.To)
	}
	if err := m.refuseRunning(ctx, a, j.To); err != nil {
		return err
	}
	if err := j.checkLocations(); err != nil {
		return err
	}
	if j.Step == stepStarted {
		live, found, err := m.read(ctx, j.Slot)
		live.Wipe()
		if err != nil {
			return err
		}
		if found {
			// The default place was never touched, so whatever reached Park
			// is a copy: undo the switch.
			if !j.Park.Zero() {
				if err := m.erase(ctx, j.Park); err != nil {
					return err
				}
			}
			return m.endJournal(a.Name)
		}
		j.Park = Location{} // the default place was empty: nothing to park
		j.Step = stepParked
	} else if j.Step == stepParked {
		if err := m.reclaim(ctx, &j); err != nil {
			return err
		}
	}
	return m.finish(ctx, a, j)
}

// reclaim parks again a login found in the default place that is neither the
// parked copy nor the target's. After a restore failed, the harness kept
// running from the default place and its refresh token rotated, so the
// parked copy is stale; finishing the switch would otherwise overwrite the
// only current login.
func (m *Manager) reclaim(ctx context.Context, j *journal) error {
	live, found, err := m.read(ctx, j.Slot)
	defer live.Wipe()
	if err != nil || !found {
		return err
	}
	for _, known := range []Location{j.Park, j.Source} {
		if known.Zero() {
			continue
		}
		s, ok, err := m.read(ctx, known)
		same := ok && s.Equal(live)
		s.Wipe()
		if err != nil || same {
			return err
		}
	}
	if j.Park.Zero() {
		j.Park = Location{Key: ParkedKey(j.Harness, j.From)}
	}
	if err := m.moveVerified(ctx, j.Park, live, m.label(*j, j.From, j.Park), "reparked"); err != nil {
		return err
	}
	return m.saveJournal(*j)
}

func (m *Manager) endJournal(harness string) error {
	if err := os.Remove(m.journalFile(harness)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return failure.File("remove the switch journal", m.journalFile(harness), err)
	}
	return nil
}

// refuseRunning stops a switch while the harness runs: it would write its
// old login back over the new one.
func (m *Manager) refuseRunning(ctx context.Context, a Adapter, to string) error {
	running, err := reset.IsRunning(ctx, reset.OS(m.machine.GOOS), reset.Runner(m.run), a.Name)
	if err != nil {
		return failure.Newf("cannot check whether "+a.DisplayName()+" is running", "%v", err).Wrapping(err).
			WithHint("restore the system process-list command and retry ax account use %s %s", a.Name, to)
	}
	if !running {
		return nil
	}
	hint := fmt.Sprintf("quit %s, then ax account use %s %s --everywhere", a.Binary(), a.Name, to)
	if !a.Supports(PlacementDir) {
		hint = fmt.Sprintf("quit %s, then ax account use %s %s", a.Binary(), a.Name, to)
	}
	return failure.Newf("cannot switch "+a.DisplayName()+" login", "%s is running and would write its old login back", a.Binary()).WithHint("%s", hint)
}

func offlineSwap(a Adapter, to string) error {
	return failure.New("cannot switch the default "+a.DisplayName()+" login", "offline mode cannot access credentials").
		WithHint("ax account use %s %s --everywhere", a.Name, to)
}

// swap moves the login of account to into the harness's default place and
// the login there out to its own place, or into ax's parked entry. The
// journal tracks the write to the destination and the subsequent removal
// of the source so recovery can finish an interrupted move. empty allows
// a target without a login, leaving the default place ready for sign-in.
func (m *Manager) swap(ctx context.Context, a Adapter, to string, empty bool) error {
	if !a.Supports(PlacementSlot) {
		return failure.Newf("cannot switch the default "+a.DisplayName()+" login", "%s has no default login that other apps share", a.DisplayName()).
			WithHint("ax account use %s %s", a.Name, to)
	}
	if m.offline {
		return offlineSwap(a, to)
	}
	unlock, err := m.lock(m.stateDir, "swap-"+a.Name+".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.recoverLocked(ctx, a); err != nil {
		return err
	}
	if err := m.refuseRunning(ctx, a, to); err != nil {
		return err
	}
	r, err := m.load()
	if err != nil {
		return err
	}
	from := r.occupant(a.Name)
	if from == to {
		return nil
	}
	j, err := m.plan(ctx, a, r, from, to, empty)
	if err != nil {
		return err
	}
	if err := m.saveJournal(j); err != nil {
		return err
	}
	if err := m.crashAt("journaled"); err != nil {
		return err
	}
	if err := m.park(ctx, &j); err != nil {
		return err
	}
	return m.finish(ctx, a, j)
}

// plan decides the places of a swap before anything moves.
func (m *Manager) plan(ctx context.Context, a Adapter, r *Registry, from, to string, empty bool) (journal, error) {
	j := journal{Harness: a.Name, From: from, To: to, Step: stepStarted, Park: Location{Key: ParkedKey(a.Name, from)}}
	slot, err := a.Live(m.machine, "")
	if err != nil {
		return journal{}, err
	}
	j.Slot = slot
	if occupant, _ := r.find(a.Name, from); occupant.Dir != "" {
		// An account with a directory gets its login back there, unless the
		// user has signed in there again: a login is never overwritten.
		if own, err := a.Live(m.machine, occupant.Dir); err == nil && own != slot {
			if taken, err := m.holds(ctx, own); err == nil && !taken {
				j.Park = own
			}
		}
	}
	target, _ := r.find(a.Name, to)
	switch {
	case target.Parked:
		j.Source = Location{Key: ParkedKey(a.Name, to)}
	case target.Dir != "":
		if j.Source, err = a.Live(m.machine, target.Dir); err != nil {
			return journal{}, err
		}
	}
	if !j.Source.Zero() {
		if err := j.checkLocations(); err != nil {
			return journal{}, err
		}
		if found, err := m.holds(ctx, j.Source); err != nil || found {
			return j, err
		}
	}
	if empty {
		j.Source = Location{} // nothing to restore: the default place is left empty to sign in there
		return j, nil
	}
	e := failure.Newf("cannot switch "+a.DisplayName()+" to "+target.Nickname, "%s is not signed in", target.Nickname)
	if r.away(target) {
		// Its parked entry is gone; signing in there would act on another login.
		return journal{}, e.WithHint("ax account status %s", a.Name)
	}
	return journal{}, e.WithHint("ax account login %s %s", a.Name, target.ID)
}

// park moves the occupant's login out of the default place to Park.
func (m *Manager) park(ctx context.Context, j *journal) error {
	if err := j.checkLocations(); err != nil {
		return err
	}
	live, found, err := m.read(ctx, j.Slot)
	defer live.Wipe()
	if err != nil {
		return err
	}
	if !found {
		j.Park = Location{}
	} else if err := m.moveVerified(ctx, j.Park, live, m.label(*j, j.From, j.Park), "park-written"); err != nil {
		return err
	}
	j.Step = stepParked
	if err := m.saveJournal(*j); err != nil {
		return err
	}
	return m.crashAt("parked")
}

func sameCredentialFile(a, b string) bool {
	return sameFile(a, b) || filepath.Base(a) == filepath.Base(b) && sameFile(filepath.Dir(a), filepath.Dir(b))
}

func (j journal) checkLocations() error {
	locations := []Location{j.Slot, j.Park, j.Source}
	for i, a := range locations {
		for _, b := range locations[i+1:] {
			if !a.Zero() && (a == b || a.File != "" && b.File != "" && sameCredentialFile(a.File, b.File)) {
				return failure.New("cannot move account login", "two credential locations refer to the same entry")
			}
		}
	}
	return nil
}

// finish carries a swap from its journal's step to the end. Every step can
// run again, so a crash anywhere after parking is finished, not undone.
func (m *Manager) finish(ctx context.Context, a Adapter, j journal) error {
	if err := j.checkLocations(); err != nil {
		return err
	}
	if j.Step == stepParked {
		if err := m.restore(ctx, j); err != nil {
			return err
		}
		j.Step = stepRestored
		if err := m.saveJournal(j); err != nil {
			return err
		}
		if err := m.crashAt("restored"); err != nil {
			return err
		}
	}
	if j.Step == stepRestored {
		if !j.Source.Zero() {
			if err := m.erase(ctx, j.Source); err != nil {
				return err
			}
		}
		if err := m.crashAt("source-erased"); err != nil {
			return err
		}
		j.Step = stepCleared
		if err := m.saveJournal(j); err != nil {
			return err
		}
		if err := m.crashAt("cleared"); err != nil {
			return err
		}
	}
	if err := m.update(func(r *Registry) error { record(r, j); return nil }); err != nil {
		return err
	}
	if err := m.crashAt("registered"); err != nil {
		return err
	}
	return m.endJournal(a.Name)
}

// restore writes the target's login into the default place, or empties it.
func (m *Manager) restore(ctx context.Context, j journal) error {
	if j.Source.Zero() {
		return m.erase(ctx, j.Slot)
	}
	s, found, err := m.read(ctx, j.Source)
	defer s.Wipe()
	if err != nil {
		return err
	}
	if !found {
		return m.vacate(ctx, j)
	}
	return m.moveVerified(ctx, j.Slot, s, m.label(j, j.To, j.Slot), "slot-written")
}

// vacate ends a switch whose target login is gone. ax erases the source only
// once the journal says restored, so it was deleted outside ax. Refusing would
// stop every account command, each of which finishes the switch first;
// instead the default place is emptied, where the target signs in again. Its
// login is only erased when it is the copy safe at Park.
func (m *Manager) vacate(ctx context.Context, j journal) error {
	live, inSlot, err := m.read(ctx, j.Slot)
	defer live.Wipe()
	if err != nil || !inSlot || j.Park.Zero() {
		return err
	}
	parked, ok, err := m.read(ctx, j.Park)
	defer parked.Wipe()
	if err != nil || !ok || !parked.Equal(live) {
		return err
	}
	return m.erase(ctx, j.Slot)
}

// record writes a finished swap into the registry.
func record(r *Registry, j journal) {
	parked := j.Park == Location{Key: ParkedKey(j.Harness, j.From)}
	from, _ := r.find(j.Harness, j.From)
	from.Parked = parked
	r.put(from)
	to, _ := r.find(j.Harness, j.To)
	to.Parked = false
	r.put(to)
	r.setOccupant(j.Harness, j.To)
}

// label is what the OS shows for an entry: ax's own entries say whose login
// they hold; a harness's entry keeps the name the harness gives it.
func (m *Manager) label(j journal, id string, l Location) string {
	if l.Key == ParkedKey(j.Harness, id) {
		return "ax: parked " + j.Harness + " login of " + id
	}
	return l.Key.Service
}

package awake

import (
	"agenttricks/internal/failure"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// record is everything awake keeps between processes: who wants the machine
// awake, what the holder process does about it, and how to undo system changes.
type record struct {
	Policies    map[string]Config `json:"policies,omitempty"`
	Owners      []Owner           `json:"owners"`
	Config      Config            `json:"config"`
	Started     time.Time         `json:"started"`
	EmptySince  time.Time         `json:"empty_since,omitzero"`
	Holder      int               `json:"holder,omitempty"`
	Heartbeat   time.Time         `json:"heartbeat,omitzero"`
	Active      bool              `json:"active"`
	Paused      string            `json:"paused,omitempty"`
	LidApplied  bool              `json:"lid_applied,omitempty"`
	OnBattery   bool              `json:"on_battery"`
	Targets     []Target          `json:"targets,omitempty"`
	Unsupported []Target          `json:"unsupported,omitempty"`
	Notes       []string          `json:"notes,omitempty"`
	// Restore holds the commands that undo elevated steps. They are kept
	// until they succeed so that off and uninstall can finish the job.
	Restore [][]string `json:"restore,omitempty"`
}

func (m *Manager) path() string { return filepath.Join(m.Dir, "awake.json") }

func (m *Manager) load() (record, error) {
	var r record
	data, err := os.ReadFile(m.path())
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("read keep-awake state: %w", err)
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return record{}, failure.File("read the keep-awake state", m.path(), err).WithHint("ax awake off resets it")
	}
	if r.Policies == nil {
		r.Policies = map[string]Config{}
		for i, owner := range r.Owners {
			r.Policies[owner.Name] = r.Config
			if !r.Started.IsZero() && (owner.Since.IsZero() || r.Started.Before(owner.Since)) {
				r.Owners[i].Since = r.Started
			}
		}
	}
	return r, nil
}

// save writes atomically so a crash never leaves half a record.
func (m *Manager) save(r record) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return fmt.Errorf("create keep-awake state directory: %w", err)
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode keep-awake state: %w", err)
	}
	tmp, err := os.CreateTemp(m.Dir, ".awake-*")
	if err != nil {
		return fmt.Errorf("write keep-awake state: %w", err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name()) // best effort: the write already failed
		return fmt.Errorf("write keep-awake state: %w", err)
	}
	if err := os.Rename(tmp.Name(), m.path()); err != nil {
		os.Remove(tmp.Name()) // best effort: the rename already failed
		return fmt.Errorf("write keep-awake state: %w", err)
	}
	return nil
}

// clear removes the state file and lock, and the directory if now empty.
func (m *Manager) clear() {
	for _, name := range []string{"awake.json", "awake.lock"} {
		os.Remove(filepath.Join(m.Dir, name)) // absent is the goal
	}
	os.Remove(m.Dir) // fails while other files remain, which is fine
}

// live drops owners that ended: past Until, or tied to a process that exited.
func (m *Manager) live(r *record) {
	now := m.Now()
	kept := r.Owners[:0]
	for _, o := range r.Owners {
		c := r.Policies[o.Name]
		timeout := c.Timeout > 0 && !o.Since.IsZero() && !now.Before(o.Since.Add(c.Timeout))
		if timeout || !o.Until.IsZero() && !now.Before(o.Until) || o.PID > 0 && !m.Alive(o.PID) {
			r.Config = c
			if timeout {
				r.Config.Linger = 0
			}
			delete(r.Policies, o.Name)
			continue
		}
		kept = append(kept, o)
	}
	r.Owners = kept
}

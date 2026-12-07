package reset

import (
	"agenttricks/internal/failure"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/filelock"
)

// Manager keeps reset backups under Dir. A backup is the cleared paths moved
// (not copied) into Dir, so undo is an exact move back and a reset of a large
// history costs no extra space or time.
type Manager struct {
	Dir  string // reset state directory
	Keep int    // backups to keep; below 1 keeps only the newest
	Now  func() time.Time
}

// Backup describes one reset that can be undone.
type Backup struct {
	ID      string       `json:"id"`
	Created time.Time    `json:"created"`
	Items   []BackupItem `json:"items"`
}

// BackupItem is one cleared path and where it is stored.
type BackupItem struct {
	Harness  string `json:"harness,omitempty"`
	Original string `json:"original"`
	Stored   string `json:"stored"` // relative to the backup directory
	Size     int64  `json:"size"`
}

// DefaultManager keeps backups in ax's state directory: AX_STATE_DIR, else
// under the user's config directory, the root hooks and keep-awake use too.
func DefaultManager(keep int) *Manager {
	dir, err := dirs.StateOf(dirs.Reset)
	if err != nil {
		// Without a home a backup can still be made and undone in this session.
		dir = filepath.Join(os.TempDir(), "ax", "state", dirs.Reset)
	}
	return &Manager{Dir: dir, Keep: keep, Now: time.Now}
}

func (m *Manager) backupDir(id string) string { return filepath.Join(m.Dir, id) }

func (m *Manager) locked(ctx context.Context, fn func() error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.MkdirAll(m.Dir, 0o700); err != nil {
			return fmt.Errorf("create reset state directory: %w", err)
		}
		f, err := filelock.AcquireRemovableContext(ctx, filepath.Join(m.Dir, "reset.lock"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} // uninstall removed the empty directory
		if err != nil {
			return fmt.Errorf("lock reset state: %w", err)
		}
		defer f.Close()
		return fn()
	}
}

// Apply clears plan.Clear. With backup the paths are moved aside first and the
// returned Backup can be undone; without it they are deleted. A failure part
// way puts everything already moved back; a backup that holds the only copy of
// anything is never deleted.
func (m *Manager) Apply(ctx context.Context, plan Plan, backup bool) (Backup, error) {
	if len(plan.Clear) == 0 {
		return Backup{}, nil
	}
	var result Backup
	err := m.locked(ctx, func() error {
		if !backup {
			for _, item := range plan.Clear {
				if err := os.RemoveAll(item.Path); err != nil {
					return fmt.Errorf("clear %s: %w", item.Path, err)
				}
			}
			return nil
		}
		expired, err := m.pruningCandidates()
		if err != nil {
			return err
		}
		if result, err = m.create(); err != nil {
			return err
		}
		for i, item := range plan.Clear {
			result.Items = append(result.Items, BackupItem{Harness: item.Harness, Original: item.Path,
				Stored: filepath.Join("files", strconv.Itoa(i)), Size: item.Size})
		}
		// Undo skips absent stored files, so the entire recovery map can be
		// committed before moving even the first original.
		if err := m.writeManifest(result); err != nil {
			return m.abandon(&result, err)
		}
		for _, item := range result.Items {
			if err := moveTree(item.Original, filepath.Join(m.backupDir(result.ID), item.Stored)); err != nil {
				return m.abandon(&result, fmt.Errorf("clear %s: %w", item.Original, err))
			}
		}
		for _, old := range expired {
			if err := os.RemoveAll(m.backupDir(old.ID)); err != nil {
				return m.abandon(&result, fmt.Errorf("prune backup %s: %w", old.ID, err))
			}
		}
		return nil
	})
	return result, err
}

// create makes a new, empty backup directory with an ID no other backup has.
// The directory is created exclusively, so two applies never share one.
func (m *Manager) create() (Backup, error) {
	now := m.Now().UTC()
	base := now.Format("20060102T150405.000000000Z")
	for n := 0; n < 1000; n++ {
		id := base
		if n > 0 {
			id = base + "-" + strconv.Itoa(n)
		}
		err := os.Mkdir(m.backupDir(id), 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return Backup{}, fmt.Errorf("create backup: %w", err)
		}
		if err := os.Mkdir(filepath.Join(m.backupDir(id), "files"), 0o700); err != nil {
			os.Remove(m.backupDir(id)) // empty, nothing else lives there yet
			return Backup{}, fmt.Errorf("create backup: %w", err)
		}
		return Backup{ID: id, Created: now}, nil
	}
	return Backup{}, errors.New("create backup: could not find an unused backup ID")
}

// abandon undoes a failed apply. The backup directory goes only when every
// stored item is back where it came from; otherwise the manifest of what is
// still stored is written and the backup is kept, so ax reset undo can finish.
func (m *Manager) abandon(b *Backup, cause error) error {
	left := m.rollback(*b)
	if len(left) == 0 {
		return errors.Join(cause, os.RemoveAll(m.backupDir(b.ID)))
	}
	b.Items = left
	return errors.Join(cause, m.writeManifest(*b),
		fmt.Errorf("could not move everything back; backup %s keeps the rest, ax reset undo %s restores it", b.ID, b.ID))
}

func (m *Manager) writeManifest(b Backup) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return fmt.Errorf("encode backup manifest: %w", err)
	}
	path := filepath.Join(m.backupDir(b.ID), "manifest.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write backup manifest: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("write backup manifest: %w", err)
	}
	return nil
}

// rollback moves everything stored so far back and returns the items it could
// not.
func (m *Manager) rollback(b Backup) []BackupItem {
	var left []BackupItem
	for _, item := range b.Items {
		stored := filepath.Join(m.backupDir(b.ID), item.Stored)
		if _, err := os.Lstat(stored); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				left = append(left, item)
			}
			continue // absent items were never moved or are already back
		}
		if err := moveTree(stored, item.Original); err != nil {
			left = append(left, item)
		}
	}
	return left
}

// List returns the backups, newest first.
func (m *Manager) List() ([]Backup, error) {
	entries, err := os.ReadDir(m.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list reset backups: %w", err)
	}
	var backups []Backup
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.Dir, entry.Name(), "manifest.json"))
		if errors.Is(err, os.ErrNotExist) {
			files, listErr := os.ReadDir(filepath.Join(m.Dir, entry.Name(), "files"))
			if (listErr == nil || errors.Is(listErr, os.ErrNotExist)) && len(files) == 0 {
				continue
			}
		}
		if err != nil {
			return nil, fmt.Errorf("read reset manifest for %s (backup retained): %w", entry.Name(), err)
		}
		var b Backup
		if err := json.Unmarshal(data, &b); err != nil {
			return nil, fmt.Errorf("read backup %s: %w", entry.Name(), err)
		}
		backups = append(backups, b)
	}
	sort.Slice(backups, func(i, j int) bool { return backups[i].ID > backups[j].ID })
	return backups, nil
}

// Older reset versions could move a file before committing its manifest
// entry. Its name and original destination cannot be recovered from its index.
func (m *Manager) checkStored(b Backup) error {
	dir := filepath.Join(m.backupDir(b.ID), "files")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	listed := make(map[string]bool, len(b.Items))
	for _, item := range b.Items {
		listed[filepath.Clean(item.Stored)] = true
	}
	for _, entry := range entries {
		if !listed[filepath.Join("files", entry.Name())] {
			return fmt.Errorf("unlisted reset backup retained at %s; recover its contents manually", filepath.Join(dir, entry.Name()))
		}
	}
	return nil
}

// Undo restores a backup (the newest when id is empty) and deletes it. Paths
// that exist again are replaced by the backed-up ones. Each restored item is
// dropped from the manifest, so a retry after a failure skips it and never
// deletes what was already put back.
func (m *Manager) Undo(ctx context.Context, id string) (Backup, error) {
	var restored Backup
	err := m.locked(ctx, func() error {
		backups, err := m.List()
		if err != nil {
			return err
		}
		for _, b := range backups {
			if id == "" || b.ID == id {
				restored = b
				break
			}
		}
		switch {
		case restored.ID == "" && id == "":
			return failure.New("cannot undo a reset", "there is no reset backup to restore")
		case restored.ID == "":
			return failure.New(fmt.Sprintf("cannot find the reset backup %q", id), "no backup has that ID").WithHint("ax reset backups")
		}
		remaining := slices.Clone(restored.Items)
		for _, item := range restored.Items {
			stored := filepath.Join(m.backupDir(restored.ID), item.Stored)
			if _, err := os.Lstat(stored); err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					return fmt.Errorf("inspect stored reset item %s: %w", stored, err)
				}
				remaining = slices.DeleteFunc(remaining, func(r BackupItem) bool { return r.Stored == item.Stored })
				continue // restored by an earlier attempt
			}
			if err := m.restoreItem(stored, item); err != nil {
				return fmt.Errorf("restore %s: %w; the rest of backup %s is kept", item.Original, err, restored.ID)
			}
			remaining = slices.DeleteFunc(remaining, func(r BackupItem) bool { return r.Stored == item.Stored })
			next := restored
			next.Items = remaining
			if err := m.writeManifest(next); err != nil {
				return err
			}
		}
		if err := m.checkStored(Backup{ID: restored.ID}); err != nil {
			return err
		}
		return os.RemoveAll(m.backupDir(restored.ID))
	})
	return restored, err
}

func (m *Manager) restoreItem(stored string, item BackupItem) error {
	if err := os.MkdirAll(filepath.Dir(item.Original), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(item.Original); err != nil {
		return err
	}
	retired := filepath.Join(filepath.Dir(filepath.Dir(stored)), ".restore-cleanup", filepath.Base(stored))
	return move(stored, item.Original, retired)
}

// Reserve one retention slot for the new backup. Check every backup that
// would expire while the originals and all existing backups are intact.
func (m *Manager) pruningCandidates() ([]Backup, error) {
	backups, err := m.List()
	if err != nil {
		return nil, err
	}
	keep := max(m.Keep, 1) - 1
	expired := backups[min(keep, len(backups)):]
	for _, b := range expired {
		if err := m.checkStored(b); err != nil {
			return nil, err
		}
	}
	return expired, nil
}

// Settle serializes uninstall with reset and undo. Ordinary uninstall may
// remove empty state, but never recursively removes a backup directory.
func (m *Manager) Settle(ctx context.Context, deleteBackups bool) ([]Backup, error) {
	return m.settle(ctx, deleteBackups, os.Remove)
}

func (m *Manager) settle(ctx context.Context, deleteBackups bool, retireLock func(string) error) ([]Backup, error) {
	if _, err := os.Stat(m.Dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var backups []Backup
	err := m.locked(ctx, func() error {
		var err error
		if !deleteBackups {
			backups, err = m.List()
			if err != nil || len(backups) > 0 {
				return err
			}
		}
		entries, err := os.ReadDir(m.Dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() == "reset.lock" {
				continue
			}
			path := filepath.Join(m.Dir, entry.Name())
			if deleteBackups {
				err = os.RemoveAll(path)
			} else if entry.IsDir() {
				err = os.Remove(path)
			} else {
				return fmt.Errorf("unrecognized reset file retained at %s", path)
			}
			if err != nil {
				return fmt.Errorf("remove reset state %s: %w", path, err)
			}
		}
		// Once the name is retired, a waiter locks a fresh file. Nothing
		// below this point may touch files in the reset directory.
		return retireLock(filepath.Join(m.Dir, "reset.lock"))
	})
	if err != nil || len(backups) > 0 {
		return backups, err
	}
	if err := os.Remove(m.Dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		if entries, readErr := os.ReadDir(m.Dir); readErr != nil || len(entries) == 0 {
			return nil, err
		}
		// A new reset started after retirement and owns the directory.
	}
	return nil, nil
}

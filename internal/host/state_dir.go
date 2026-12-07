package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/filelock"
)

// IntegrationStateDir holds installation state shared by every cache configuration for this
// user. It only computes the path: it never moves, creates or deletes anything. State written
// by earlier versions is moved by migrateLegacyState, which install and uninstall call.
func IntegrationStateDir() (string, error) { return dirs.StateOf(dirs.Integrations) }

// migrateLegacyState moves state that earlier versions kept under ~/.local/state into the
// current directory. It runs only inside install and uninstall, under a lock, and never when
// AX_STATE_DIR is set: an explicit state directory has no legacy state to adopt.
func migrateLegacyState() (err error) {
	if dirs.Overridden(dirs.StateVariable) {
		return nil
	}
	root, err := dirs.State()
	if err != nil {
		return err
	}
	places := dirs.LegacyIntegrations()
	if len(places) == 0 {
		return nil
	}
	dir := filepath.Join(root, dirs.Integrations)
	legacy := places[0] // the state directory of earlier versions; the older cache copy is only read
	if legacy == dir {
		return nil
	}
	if _, err := os.Lstat(legacy); err != nil {
		return nil
	}
	if _, err := os.Lstat(dir); err == nil {
		return nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	lockPath := filepath.Join(root, "migrate.lock")
	lock, err := filelock.AcquireRemovableContext(context.Background(), lockPath)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, os.Remove(lockPath), lock.Close())
	}()
	if _, err := os.Lstat(dir); err == nil {
		return nil // another process moved it first
	}
	if _, err := os.Lstat(legacy); err != nil {
		return nil
	}
	return os.Rename(legacy, dir)
}

// CleanState prunes idle locks, empty installation directories and hook state
// left after the last hook is removed.
func CleanState() error {
	dir, err := IntegrationStateDir()
	if err != nil {
		return err
	}
	problems := []error{removeIdleLocks(dir)}
	root, err := dirs.State()
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	if !anyHooksInstalled() {
		// hook state belongs to ax hook run; with no hooks left nothing will read it
		problems = append(problems, os.RemoveAll(filepath.Join(root, dirs.Hook)))
	}
	return errors.Join(append(problems, cleanEmptyStateDirs(dir, root))...)
}

// CleanEmptyStateDirs prunes empty integration directories after setup releases its lock.
// A new install may already have written its own lock files or state there.
func CleanEmptyStateDirs() error {
	dir, err := IntegrationStateDir()
	if err != nil {
		return err
	}
	root, err := dirs.State()
	if err != nil {
		return err
	}
	return cleanEmptyStateDirs(dir, root)
}

func cleanEmptyStateDirs(dir, root string) error {
	var problems []error
	emptied := []string{dir}
	if !dirs.Overridden(dirs.StateVariable) {
		emptied = append(emptied, root, filepath.Dir(root))
	}
	for _, legacy := range dirs.LegacyIntegrations() {
		emptied = append(emptied, legacy, filepath.Dir(legacy))
	}
	for _, dir := range emptied {
		// os.Remove refuses a directory that still has content, which is the safe outcome.
		if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) && !isNotEmpty(err) {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func isNotEmpty(err error) bool {
	entries, readErr := os.ReadDir(pathOf(err))
	return readErr == nil && len(entries) != 0
}

func pathOf(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Path
	}
	return ""
}

func removeIdleLocks(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var problems []error
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".lock") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		lock, err := filelock.AcquireRemovableContext(ctx, path)
		cancel()
		if err != nil {
			continue // held by a running install, which will be cleaned by the next uninstall
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			problems = append(problems, err)
		}
		problems = append(problems, lock.Close())
	}
	return errors.Join(problems...)
}

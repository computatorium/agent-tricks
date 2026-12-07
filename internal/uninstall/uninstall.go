// Package uninstall removes what ax created on this computer beyond the
// harness integrations (CLAUDE.md R2): a keep-awake hold, run and hook state,
// caches, the user's settings and, on request, reset backups. The ax command
// and the setup tool both call it, so there is one set of teardown rules, and
// it asks internal/dirs for every location.
package uninstall

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"agenttricks/internal/awake"
	"agenttricks/internal/dirs"
	"agenttricks/internal/host"
	"agenttricks/internal/reset"
	"agenttricks/internal/usage"
)

// Options are the choices of a full uninstall.
type Options struct {
	KeepConfig    bool // leave the user's settings file
	DeleteBackups bool // also delete reset backups, the only copy of what a reset cleared
	// DeleteAccounts also deletes the account directories ax account made,
	// with their logins and history; without it they stay.
	DeleteAccounts bool
	// Accounts tears ax account down; nil uses the real one.
	Accounts Accounts
	// DeleteCommand is the command that deletes kept backups, named in the
	// note about them.
	DeleteCommand string
	// Report receives each line meant for the user. Nil discards them.
	Report func(line string)
	// AwakeOff releases the keep-awake hold and undoes elevated steps; nil
	// means awake.Off. Tests replace it.
	AwakeOff func(context.Context) error
}

// State removes ax's state, caches and settings. It reports every failure and
// still attempts the rest.
func State(ctx context.Context, o Options) error {
	off := o.AwakeOff
	if off == nil {
		off = awake.Off
	}
	// A failed off can leave an elevated step to undo, recorded in the awake
	// state with the command that finishes it; that record must survive.
	awakeErr := off(ctx)
	// Accounts go before the rest: a refusal here (a harness still running
	// with another account's login in place) must leave their logins alone,
	// and the config directory can only be removed once the registry is gone.
	problems := []error{awakeErr, removeAccounts(ctx, o), removeState(awakeErr != nil), removeCaches()}
	if !o.KeepConfig {
		problems = append(problems, removeUserSettings())
	}
	problems = append(problems, settleBackups(ctx, o), host.CleanState())
	return errors.Join(problems...)
}

// removeState removes hook, usage history and per-project state. It also
// removes keep-awake state once the hold has been released.
// Reset backups and install state have their own rules.
func removeState(keepAwake bool) error {
	root, err := dirs.State()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list ax state %s: %w", root, err)
	}
	var problems []error
	for _, entry := range entries {
		name := entry.Name()
		if name == dirs.Awake && keepAwake {
			continue
		}
		if name == dirs.Awake || name == dirs.Hook || name == dirs.UsageHistory || dirs.IsProjectName(name) {
			if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
				problems = append(problems, fmt.Errorf("remove state %s: %w", filepath.Join(root, name), err))
			}
		}
	}
	return errors.Join(problems...)
}

// removeCaches removes the research and evidence caches, the inventory caches
// that lie in the cache root itself, the usage cache files and, when that
// leaves it empty and ax chose it, the root.
func removeCaches() error {
	root, err := dirs.Cache()
	if err != nil {
		return err
	}
	var problems []error
	for _, area := range []string{dirs.Research, dirs.Evidence} {
		if err := os.RemoveAll(filepath.Join(root, area)); err != nil {
			problems = append(problems, fmt.Errorf("remove %s cache in %s: %w", area, root, err))
		}
	}
	// Inventory caches are <hash>.json beside their .lock files.
	for _, pattern := range []string{"*.json", "*.json.lock"} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		problems = append(problems, err)
		for _, path := range matches {
			problems = append(problems, removeFile(path))
		}
	}
	_, err = usage.Clean()
	return errors.Join(append(problems, err, removeRootIfEmpty(dirs.CacheVariable, root))...)
}

// removeUserSettings removes the user's settings file with its lock and any
// interrupted write beside it.
func removeUserSettings() error {
	path, err := dirs.UserSettings()
	if err != nil {
		return err
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	temporary, err := filepath.Glob(filepath.Join(dir, ".config-*.toml"))
	problems := []error{err}
	for _, file := range append([]string{path, filepath.Join(dir, "."+name+".lock")}, temporary...) {
		problems = append(problems, removeFile(file))
	}
	return errors.Join(append(problems, removeRootIfEmpty(dirs.ConfigVariable, dir))...)
}

// settleBackups deletes reset backups on request and otherwise says where
// they are: they hold data the user cleared and may want back.
func settleBackups(ctx context.Context, o Options) error {
	manager := reset.DefaultManager(0)
	backups, err := manager.Settle(ctx, o.DeleteBackups)
	if err != nil || len(backups) == 0 {
		return err
	}
	if o.Report == nil {
		return nil
	}
	o.Report(fmt.Sprintf("kept %d reset backup(s) in %s; ax reset undo needs ax, so delete them with %s or by hand", len(backups), manager.Dir, o.DeleteCommand))
	for _, b := range backups {
		o.Report(fmt.Sprintf("  %s  %d item(s)", b.ID, len(b.Items)))
	}
	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// removeRootIfEmpty removes one of ax's three root directories when nothing is
// in it, unless the user chose it through variable: that directory is theirs
// and stays, as the state root does (internal/host.CleanState).
func removeRootIfEmpty(variable, dir string) error {
	if dirs.Overridden(variable) {
		return nil
	}
	return removeIfEmpty(dir)
}

// removeIfEmpty removes a directory only when nothing is in it.
func removeIfEmpty(dir string) error {
	err := os.Remove(dir)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if entries, readErr := os.ReadDir(dir); readErr == nil && len(entries) > 0 {
		return nil
	}
	return fmt.Errorf("remove %s: %w", dir, err)
}

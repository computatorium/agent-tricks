package host

import (
	"errors"
	"fmt"
)

func upgradeBackup(name string, p integration) (*IntegrationBackup, error) {
	backup, err := (IntegrationLocation{Host: name, Dir: p.dir}).Backup()
	if err == nil && backup == nil {
		err = fmt.Errorf("cannot verify the older %s integration at %s", name, p.dir)
	}
	return backup, err
}

// ErrOutdated identifies an older receipt. Backup verifies its files before replacement.
var ErrOutdated = errors.New("integration is outdated")

// Install upgrades verified bundles in place. A modified bundle stays intact.
func Install(name, home string) ([]string, error) {
	a, err := lookup(name)
	if err != nil {
		return nil, err
	}
	if home == "" {
		if err := migrateExtensionHooks(a); err != nil {
			return nil, err
		}
	}
	resolve := func() (integration, error) { return integrationPaths(a, home) }
	p, err := resolve()
	if err != nil {
		return nil, err
	}
	paths, _, err := installIntegration(a, p, resolve, home == "", "")
	if !errors.Is(err, ErrOutdated) {
		return paths, err
	}
	// Keep the old bytes so a failed upgrade puts the working integration back.
	backup, err := upgradeBackup(name, p)
	if err != nil {
		return nil, err
	}
	target, err := backup.Replacement()
	if err != nil {
		return nil, err
	}
	targetPaths, err := target.paths()
	if err != nil {
		return nil, err
	}
	if err = backup.Remove(nil); err == nil {
		paths, _, err = installIntegration(a, targetPaths, target.paths, home == "", "")
	}
	if err != nil {
		if restoreErr := backup.Restore(); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore the earlier %s integration: %w", name, restoreErr))
		}
	}
	return paths, err
}

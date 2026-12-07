package main

import (
	"errors"
	"fmt"

	"agenttricks/internal/host"
	"agenttricks/internal/settings"
)

// skip is a harness setup leaves alone, why, and what the user can do about it.
type skip struct {
	host, reason, hint string
}

// planSetup lists the integration changes to make. A harness whose install setting is off or
// whose current files are in the way is skipped with a reason and never stops the other
// harnesses or the binary install. Modified owned files in any location still stop an update,
// because continuing would discard the user's edits.
func planSetup(cwd, action string) (changes []setupChange, skipped []skip, err error) {
	for _, h := range host.List() {
		hostChanges, skipped1, err := planHost(cwd, action, h.Name)
		if err != nil {
			return nil, nil, err
		}
		if skipped1 != nil {
			skipped = append(skipped, *skipped1)
			continue
		}
		changes = append(changes, hostChanges...)
	}
	return changes, skipped, nil
}

func planHost(cwd, action, name string) ([]setupChange, *skip, error) {
	s, err := host.Probe(name)
	if err != nil {
		return nil, nil, err
	}
	active := s.Present || s.SkillInstalled || s.SkillIssue != ""
	if action == "install" && !active {
		return nil, nil, nil
	}
	locations, err := host.ManagedLocations(name)
	if err != nil {
		return nil, nil, err
	}
	var changes []setupChange
	activeManaged := false
	if action == "update" {
		for i, location := range locations {
			change, ok, err := upgrade(location)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				changes = append(changes, change)
				activeManaged = activeManaged || i == 0
			}
		}
	}
	if !active && len(changes) == 0 {
		return nil, nil, nil
	}
	cfg, err := settings.LoadFor(cwd, "", "", name)
	if err != nil {
		return nil, nil, err
	}
	if key, disabled := disabledInstallSetting(cfg, name); disabled {
		return nil, &skip{host: name, reason: key + " is off", hint: "ax config set " + key + " on --user"}, nil
	}
	if !active || activeManaged {
		return changes, nil, nil
	}
	if s.SkillIssue != "" {
		return nil, &skip{host: name, reason: s.SkillIssue}, nil
	}
	return installActive(name, locations[0], s.SkillInstalled)
}

// installActive plans the harness's active location for install. An unmodified
// integration from an older ax is upgraded, as update would, because install
// is what people run after pulling a new version.
func installActive(name string, location host.IntegrationLocation, installed bool) ([]setupChange, *skip, error) {
	err := location.CheckInstall()
	if errors.Is(err, host.ErrOutdated) {
		change, ok, upgradeErr := upgrade(location)
		if upgradeErr == nil && ok {
			return []setupChange{change}, nil, nil
		}
		reason := err.Error()
		if upgradeErr != nil {
			reason = upgradeErr.Error()
		}
		return nil, &skip{host: name, reason: reason, hint: "move your edits aside, then run go run ./tools/setup update"}, nil
	}
	if err != nil {
		return nil, &skip{host: name, reason: err.Error()}, nil
	}
	if installed {
		return nil, nil, nil
	}
	return []setupChange{{Target: location}}, nil, nil
}

// upgrade plans replacing the ax integration at location, backing it up first.
// ok is false when ax has nothing of its own there. Backup refuses files the
// user changed, so their edits are never discarded.
func upgrade(location host.IntegrationLocation) (change setupChange, ok bool, err error) {
	backup, err := location.Backup()
	if err != nil || backup == nil {
		return setupChange{}, false, err
	}
	target, err := backup.Replacement()
	if err != nil {
		return setupChange{}, false, fmt.Errorf("plan the %s upgrade: %w", location.Host, err)
	}
	return setupChange{Target: target, Backup: backup}, true, nil
}

func disabledInstallSetting(cfg settings.Config, name string) (string, bool) {
	for _, key := range []string{"install." + name, "harness." + name + ".install"} {
		if !cfg.Enabled(key) {
			return key, true
		}
	}
	return "", false
}

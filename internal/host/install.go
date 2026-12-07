package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

type integration struct {
	base, canonical, dir, skill, manifest string
	legacySkill                           string
	files                                 map[string]string
	receiptKeys                           map[string]string
	// linked holds, for each file a link carries away from where it was declared (an account
	// directory's agents folder linked to the default one), the path it was declared at.
	linked map[string]string
}

type installation struct {
	Host   string            `json:"host"`
	SHA256 map[string]string `json:"sha256"`
	Dirs   []string          `json:"created_directories,omitempty"`
	Stage  string            `json:"stage,omitempty"`
}

func probeIntegration(a adapter, status *Status) error {
	locations, err := integrationPaths(a, "")
	if err != nil {
		return err
	}
	status.SkillPath = filepath.Join(locations.base, locations.skill)
	root, err := os.OpenRoot(locations.base)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	manifest, err := readInstallation(root, locations, a.Name)
	if err != nil {
		return err
	}
	if manifest == nil {
		if _, err := integrationFile(root, locations.skill); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		return fmt.Errorf("unmanaged skill at %s", status.SkillPath)
	}
	for _, path := range slices.Sorted(maps.Keys(locations.receiptKeys)) {
		want, ok := manifest.SHA256[locations.receiptKeys[path]]
		if !ok && throughAccountLink(locations, path) {
			continue // the integration of the directory the link reaches owns it, or nothing does
		}
		info, err := integrationFile(root, path)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("repair or upgrade %s integration with ax uninstall and ax install", a.Name)
		}
		matches, err := matchesDigest(root, path, info, want)
		if err != nil {
			return err
		}
		if !matches {
			return fmt.Errorf("integration file has been modified at %s", filepath.Join(locations.base, path))
		}
	}
	status.SkillInstalled = true
	return nil
}

func CheckInstall(name string) error {
	a, err := lookup(name)
	if err != nil {
		return err
	}
	p, err := integrationPaths(a, "")
	if err != nil {
		return err
	}
	err = checkInstall(a, p)
	if errors.Is(err, ErrOutdated) {
		_, err = upgradeBackup(name, p)
	}
	return err
}

func checkInstall(a adapter, p integration) error {
	name := a.Name
	root, err := os.OpenRoot(p.base)
	if err != nil {
		return err
	}
	defer root.Close()
	recorded, _, err := integrationReceipt(root, nil, "", p, name)
	if err != nil {
		return err
	}
	_, _, _, err = installFiles(root, p, name, recorded)
	return err
}

// installFiles works out what an install writes: the manifest, the files missing, and the files
// skipped because a shared link of an account would carry them into a directory whose own
// integration does not hold them, where removing the account would leave them behind.
func installFiles(root *os.Root, p integration, name string, recorded *installation) (manifest installation, missing, skipped []string, err error) {
	manifest = installation{Host: name, SHA256: make(map[string]string, len(p.files))}
	for _, path := range slices.Sorted(maps.Keys(p.files)) {
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(p.files[path])))
		key := p.receiptKeys[path]
		manifest.SHA256[key] = want
		info, err := integrationFile(root, path)
		if err == nil && sharedFrom(root, p, path, info, want) {
			delete(manifest.SHA256, key) // another integration owns it: record nothing, so removal leaves it
			continue
		}
		if errors.Is(err, os.ErrNotExist) && throughAccountLink(p, path) {
			delete(manifest.SHA256, key)
			skipped = append(skipped, filepath.Join(p.base, path))
			continue
		}
		if recorded != nil && recorded.SHA256[key] != want {
			return installation{}, nil, nil, fmt.Errorf("%w: an older %s integration is installed", ErrOutdated, name)
		}
		if errors.Is(err, os.ErrNotExist) {
			missing = append(missing, path)
			continue
		}
		if err != nil {
			return installation{}, nil, nil, err
		}
		if recorded == nil {
			return installation{}, nil, nil, fmt.Errorf("integration file already exists at %s", filepath.Join(p.base, path))
		}
		matches, err := matchesDigest(root, path, info, want)
		if err != nil {
			return installation{}, nil, nil, err
		}
		if !matches {
			return installation{}, nil, nil, fmt.Errorf("integration file has been modified at %s", filepath.Join(p.base, path))
		}
	}
	return manifest, missing, skipped, nil
}

func installIntegration(a adapter, p integration, resolve func() (integration, error), remember bool, stage string) (paths, skipped []string, err error) {
	name := a.Name
	state, pending, unlock, err := lockIntegration(p, name)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	p, err = refreshIntegrationPaths(resolve, p)
	if err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(p.base)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()

	recorded, native, err := integrationReceipt(root, state, pending, p, name)
	if err != nil {
		return nil, nil, err
	}
	if stage != "" && recorded != nil && recorded.Stage != stage {
		return nil, nil, fmt.Errorf("%s integration changed before setup at %s", name, p.dir)
	}
	manifest, missing, skipped, err := installFiles(root, p, name, recorded)
	if err != nil {
		return nil, nil, err
	}
	if recorded != nil {
		manifest = *recorded
	} else if stage != "" {
		manifest.Stage = stage
	} else if manifest.Stage, err = stageID(); err != nil {
		return nil, nil, err
	}

	paths, err = completeInstall(a, state, root, pending, p, manifest, missing, recorded != nil, native, remember)
	return paths, skipped, err
}

// completeInstall records the install, publishes the files and clears what the install left behind.
func completeInstall(a adapter, state, root *os.Root, pending string, p integration, manifest installation, missing []string, hadRecord, native, remember bool) ([]string, error) {
	name := a.Name
	if manifest.Stage != "" {
		if err := recordInstall(state, root, pending, p, &manifest, missing, hadRecord, native); err != nil {
			return nil, err
		}
	}
	if remember && a.envSkillDir != nil {
		if err := rememberIntegration(state, p, name); err != nil {
			return nil, err
		}
	}
	if !native {
		data, err := json.Marshal(manifest)
		if err != nil {
			return nil, err
		}
		p.files[p.manifest] = string(data) + "\n"
		missing = append([]string{p.manifest}, missing...)
	}
	paths, err := publish(root, p, missing, manifest.Stage)
	if err != nil {
		return nil, err
	}
	if err := clearStages(root, p, manifest.Stage); err != nil {
		return paths, err
	}
	return paths, clearIntegrationJournal(state, pending, p, name)
}

// recordInstall writes the ownership receipt, with the directories the install will create, before
// any file is published, so an interrupted install can be undone.
func recordInstall(state, root *os.Root, pending string, p integration, manifest *installation, missing []string, hadRecord, native bool) error {
	dirs, err := absentParents(root, p, missing)
	if err != nil {
		return err
	}
	manifest.Dirs = append(manifest.Dirs, dirs...)
	slices.Sort(manifest.Dirs)
	manifest.Dirs = slices.Compact(manifest.Dirs)
	if !hadRecord || !native || len(dirs) != 0 {
		if err := writeReceipt(state, pending, *manifest, ""); err != nil {
			return err
		}
	}
	if native && len(dirs) != 0 {
		return writeReceipt(root, p.manifest, *manifest, manifest.Stage)
	}
	return nil
}

// Remove removes a harness's integration. With no home it removes every location ax installed
// into (a CODEX_HOME that has since changed included), the harness hooks and the state they left.
func Remove(name, home string) ([]string, error) {
	a, err := lookup(name)
	if err != nil {
		return nil, err
	}
	if home == "" {
		return removeEverywhere(name)
	}
	p, err := integrationPaths(a, home)
	if err != nil {
		return nil, err
	}
	return removeIntegration(a, p, func() (integration, error) {
		return integrationPaths(a, home)
	}, integrationRemoval{})
}

type integrationRemoval struct {
	stage   string
	backup  *IntegrationBackup
	prepare func() error
}

func removeIntegration(a adapter, p integration, resolve func() (integration, error), removal integrationRemoval) ([]string, error) {
	name := a.Name
	if present, err := integrationPresent(p, name); err != nil || !present {
		if err == nil && removal.backup != nil {
			err = fmt.Errorf("%s integration changed before update at %s", name, p.dir)
		}
		return nil, err
	}
	state, pending, unlock, err := lockIntegration(p, name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err = refreshIntegrationPaths(resolve, p)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(p.base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	manifest, native, err := integrationReceipt(root, state, pending, p, name)
	if err != nil {
		return nil, err
	}
	if removal.stage != "" && (manifest == nil || manifest.Stage != removal.stage) {
		return nil, nil
	}
	if removal.backup != nil {
		if err := removal.backup.checkCurrent(root, p, manifest); err != nil {
			return nil, err
		}
	}
	if manifest == nil {
		return nil, forgetIntegration(state, p, name)
	}
	if removal.prepare != nil {
		if err := removal.prepare(); err != nil {
			return nil, err
		}
	}
	return deleteIntegration(state, root, pending, p, name, manifest, native)
}

// deleteIntegration removes the files the receipt owns, then the receipt, the directories the
// install created and the journal.
func deleteIntegration(state, root *os.Root, pending string, p integration, name string, manifest *installation, native bool) ([]string, error) {
	removed, failures := removeOwnedFiles(root, p, manifest)
	if err := clearStages(root, p, manifest.Stage); err != nil {
		failures = append(failures, err)
	}
	if len(failures) != 0 {
		return removed, errors.Join(failures...)
	}
	if native {
		if len(manifest.Dirs) != 0 {
			if err := writeReceipt(state, pending, *manifest, ""); err != nil {
				return removed, err
			}
		}
		if err := removeIfPresent(root, p.manifest); err != nil {
			return removed, err
		}
	}
	if err := root.Close(); err != nil {
		return removed, err
	}
	if err := removeCreatedDirectories(manifest.Dirs); err != nil {
		return removed, err
	}
	return removed, errors.Join(clearIntegrationJournal(state, pending, p, name), forgetIntegration(state, p, name))
}

// removeOwnedFiles deletes the files the receipt owns, keeping any the user has changed.
func removeOwnedFiles(root *os.Root, p integration, manifest *installation) (removed []string, failures []error) {
	for _, path := range slices.Sorted(maps.Keys(p.files)) {
		digest, ok := manifest.SHA256[p.receiptKeys[path]]
		if !ok {
			continue
		}
		if err := removeOwnedFile(root, path, digest); err == nil {
			removed = append(removed, filepath.Join(p.base, path))
		} else if !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return removed, failures
}

func removeEverywhere(name string) ([]string, error) {
	// Hooks go first: a hook file ax created may be the last thing keeping a directory alive.
	_, hookErr := RemoveHooks(context.Background(), name, false)
	removed, err := RemoveManaged(name)
	return removed, errors.Join(hookErr, err, CleanState())
}

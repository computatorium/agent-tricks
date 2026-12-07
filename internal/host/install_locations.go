package host

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func locationName(p integration, host string) string {
	return host + "-" + integrationKey(p, host) + ".location"
}

func readLocation(state *os.Root, name string) (string, error) {
	info, err := integrationFile(state, name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	file, err := openRegular(state, name, info)
	if err != nil {
		return "", err
	}
	defer file.Close()
	const maxPath = 32 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxPath+1))
	if err != nil {
		return "", err
	}
	dir := string(data)
	if len(data) > maxPath || !validLocationDir(dir) {
		return "", fmt.Errorf("invalid integration location at %s", filepath.Join(state.Name(), name))
	}
	return dir, nil
}

func validLocationDir(dir string) bool {
	return filepath.IsAbs(dir) && filepath.Clean(dir) == dir
}

func rememberIntegration(state *os.Root, p integration, host string) error {
	return writeIntegrationState(state, locationName(p, host), p.dir, "")
}

func forgetIntegration(state *os.Root, p integration, host string) error {
	name := locationName(p, host)
	dir, err := readLocation(state, name)
	if err != nil || dir != p.dir {
		return err
	}
	return removeIfPresent(state, name)
}

// IntegrationLocation identifies a native bundle independently of environment overrides.
type IntegrationLocation struct {
	Host string `json:"host"`
	Dir  string `json:"skill_directory"`
}

func (l IntegrationLocation) resolve() (adapter, integration, error) {
	a, err := lookup(l.Host)
	if err != nil {
		return adapter{}, integration{}, err
	}
	if !validLocationDir(l.Dir) {
		return a, integration{}, fmt.Errorf("invalid %s integration location %q", l.Host, l.Dir)
	}
	p, err := integrationAt(a, l.Dir)
	if err == nil && p.dir != l.Dir {
		err = fmt.Errorf("native integration location changed at %s", l.Dir)
	}
	return a, p, err
}

func (l IntegrationLocation) paths() (integration, error) {
	_, p, err := l.resolve()
	return p, err
}

func (l IntegrationLocation) CheckInstall() error {
	a, p, err := l.resolve()
	if err != nil {
		return err
	}
	return checkInstall(a, p)
}

func (l IntegrationLocation) InstallForSetup(stage string) ([]string, error) {
	if err := validateSetupStage(stage); err != nil {
		return nil, err
	}
	a, p, err := l.resolve()
	if err != nil {
		return nil, err
	}
	if err := migrateExtensionHooks(a); err != nil {
		return nil, err
	}
	paths, _, err := installIntegration(a, p, l.paths, true, stage)
	return paths, err
}

// InstallForAccount is InstallForSetup for an account directory of ax account. It also returns
// the files it left out: those a shared link would carry into the default directory while that
// directory's own integration does not hold them, so removing the account could not remove them.
func (l IntegrationLocation) InstallForAccount(stage string) (installed, skipped []string, err error) {
	if err := validateSetupStage(stage); err != nil {
		return nil, nil, err
	}
	a, p, err := l.resolve()
	if err != nil {
		return nil, nil, err
	}
	return installIntegration(a, p, l.paths, true, stage)
}

// Remove removes the integration at this location, with the files it owns through shared links,
// and forgets the location. One that is not installed is not an error.
func (l IntegrationLocation) Remove() ([]string, error) {
	a, p, err := l.resolve()
	if err != nil {
		return nil, err
	}
	return removeIntegration(a, p, l.paths, integrationRemoval{})
}

func (l IntegrationLocation) RemoveForSetup(stage string) error {
	if err := validateSetupStage(stage); err != nil {
		return err
	}
	a, p, err := l.resolve()
	if err != nil {
		return err
	}
	_, err = removeIntegration(a, p, l.paths, integrationRemoval{stage: stage})
	return err
}

func validateSetupStage(stage string) error {
	if bytes, err := hex.DecodeString(stage); err != nil || len(bytes) != 8 {
		return fmt.Errorf("invalid setup transaction ID %q", stage)
	}
	return nil
}

// ManagedLocations returns the active location first, followed by registered locations.
func ManagedLocations(name string) ([]IntegrationLocation, error) {
	a, err := lookup(name)
	if err != nil {
		return nil, err
	}
	active, err := integrationPaths(a, "")
	if err != nil {
		return nil, err
	}
	locations := []IntegrationLocation{{Host: name, Dir: active.dir}}
	dir, err := IntegrationStateDir()
	if err != nil {
		return locations, err
	}
	state, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return locations, nil
	}
	if err != nil {
		return locations, err
	}
	defer state.Close()
	entries, err := fs.ReadDir(state.FS(), ".")
	if err != nil {
		return locations, err
	}
	var problems []error
	for _, entry := range entries {
		key := entry.Name()
		if !strings.HasPrefix(key, name+"-") || !strings.HasSuffix(key, ".location") {
			continue
		}
		dir, err := readLocation(state, key)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if dir == "" || dir == active.dir {
			continue
		}
		location := IntegrationLocation{Host: name, Dir: dir}
		p, err := location.paths()
		if err == nil && locationName(p, name) != key {
			err = fmt.Errorf("invalid registration for native integration at %s", dir)
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		locations = append(locations, location)
	}
	return locations, errors.Join(problems...)
}

// RemoveManaged removes the active and previously registered native locations for a host.
func RemoveManaged(name string) ([]string, error) {
	locations, err := ManagedLocations(name)
	problems := []error{err}
	var removed []string
	for _, location := range locations {
		a, p, err := location.resolve()
		if err != nil {
			problems = append(problems, err)
			continue
		}
		paths, err := removeIntegration(a, p, location.paths, integrationRemoval{})
		removed = append(removed, paths...)
		problems = append(problems, err)
	}
	return removed, errors.Join(problems...)
}

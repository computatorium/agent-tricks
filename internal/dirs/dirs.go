// Package dirs is the one answer to "where does ax keep its files on this
// computer". Every other package asks here, so the AX_* overrides are honoured
// the same way everywhere and ax uninstall knows everything there is to remove.
package dirs

import (
	"agenttricks/internal/failure"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// The variables that move ax's directories.
const (
	StateVariable  = "AX_STATE_DIR"
	CacheVariable  = "AX_CACHE_DIR"
	ConfigVariable = "AX_CONFIG_HOME"
)

// State areas: directories under the state root.
const (
	Awake        = "awake"                // keep-awake owners and pending undo steps
	Hook         = "hook"                 // one small file per hooked session
	Reset        = "reset"                // reset backups
	Integrations = "harness-integrations" // install locks and receipts of interrupted installs
	Accounts     = "accounts"             // account receipts, swap journals and their locks; never a secret
	Shims        = "shims"                // the PATH launchers ax account installs: links to the ax program
	UsageHistory = "usage"                // manual records for subscription quotas
)

// AccountsFile is the name of the account registry in the config directory.
const AccountsFile = "accounts.json"

// Cache areas: directories under the cache root.
const (
	Research = "research" // public search and page cache, pacing locks
	Evidence = "evidence" // refreshed model prices and scores
	Usage    = "usage"    // parsed usage logs, limit samples, alerts sent
)

// SettingsFile is the name of the settings file in the config directory and
// in a project's .ax directory.
const SettingsFile = "config.toml"

// State is the root of ax's per-user state: AX_STATE_DIR, else ax/state in
// the user configuration directory (Application Support on macOS, AppData on
// Windows, XDG_CONFIG_HOME or ~/.config elsewhere).
func State() (string, error) {
	return root(StateVariable, os.UserConfigDir, "ax", "state")
}

// Cache is the root of ax's caches: AX_CACHE_DIR, else ax in the user cache
// directory. Inventory caches lie directly in it; the rest in its areas.
func Cache() (string, error) {
	return root(CacheVariable, os.UserCacheDir, "ax")
}

// Config is the directory of the user's settings, commands and prompts:
// AX_CONFIG_HOME, else ax in the user configuration directory.
func Config() (string, error) {
	return root(ConfigVariable, os.UserConfigDir, "ax")
}

// root resolves one of the three directories. The result is absolute: a hook
// runs in another working directory than the command that wrote the state.
func root(variable string, base func() (string, error), under ...string) (string, error) {
	if dir := os.Getenv(variable); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("resolve %s=%s: %w", variable, dir, err)
		}
		return abs, nil
	}
	dir, err := base()
	if err != nil {
		return "", failure.New("cannot find where ax keeps its files", failure.Explain(err)).Wrapping(err).WithHint("%s=DIRECTORY", variable)
	}
	return filepath.Join(append([]string{dir}, under...)...), nil
}

// Overridden reports whether one of the three variables moves its directory.
// A directory the user chose is theirs: ax empties it and leaves it in place.
func Overridden(variable string) bool { return os.Getenv(variable) != "" }

// StateOf is the directory of one state area.
func StateOf(area string) (string, error) { return under(State, area) }

// CacheOf is the directory of one cache area.
func CacheOf(area string) (string, error) { return under(Cache, area) }

func under(parent func() (string, error), area string) (string, error) {
	dir, err := parent()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, area), nil
}

// UserSettings is the path of the user's settings file.
func UserSettings() (string, error) { return under(Config, SettingsFile) }

// Project is where the runs, checkpoints and patches of one project are kept:
// a directory under the state root named by a hash of the project's resolved
// path, so two checkouts never share state.
func Project(resolvedPath string) (string, error) {
	sum := sha256.Sum256([]byte(resolvedPath))
	return StateOf(hex.EncodeToString(sum[:ProjectNameLength/2]))
}

// ProjectNameLength is the length of a project state directory's name.
const ProjectNameLength = 32

// IsProjectName reports whether name is a project state directory's name.
func IsProjectName(name string) bool {
	if len(name) != ProjectNameLength {
		return false
	}
	for _, c := range name {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// LegacyIntegrations lists where earlier versions kept install state, newest
// first. Install moves it and uninstall removes what is left empty.
func LegacyIntegrations() []string {
	var legacy []string
	if home, err := os.UserHomeDir(); err == nil {
		legacy = append(legacy, filepath.Join(home, ".local", "state", "ax", Integrations))
	}
	if cache, err := os.UserCacheDir(); err == nil {
		legacy = append(legacy, filepath.Join(cache, "ax", Integrations))
	}
	return legacy
}

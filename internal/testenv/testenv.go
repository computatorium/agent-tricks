// Package testenv keeps tests off the real computer. Every package's TestMain
// calls Main, which points the home directory and every ax and harness
// location at one temporary directory before any test runs (CLAUDE.md, Tests).
package testenv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// marker carries the test directory to processes a test starts, such as a
// built ax or the test binary run again, so they share the parent's isolation
// instead of making and deleting their own.
const marker = "AX_TEST_ISOLATED"

// located are the variables that lead to a home, config, cache, state or
// harness directory. Each gets its own directory under the test directory.
var located = []string{
	"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA",
	"AX_STATE_DIR", "AX_CACHE_DIR", "AX_CONFIG_HOME",
	"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR", "OPENCODE_CONFIG_DIR", "CURSOR_CONFIG_DIR",
}

// cleared are variables that would make a test behave as if run inside a
// harness or with the user's keys, and harness locations whose default is
// already under the home directory.
var cleared = []string{"AX_HOST", "COPILOT_HOME", "HERMES_HOME", "TAVILY_API_KEY", "MOJEEK_API_KEY", "AX_SEARXNG_URL", "AX_WIKIMEDIA_CONTACT"}

var dir string

// Dir is the temporary directory the tests are confined to.
func Dir() string { return dir }

// GoBuildEnv captures the caller's Go caches before Main isolates the home.
// Fixture binaries then use the same inputs as go test and build offline.
func GoBuildEnv() []string {
	env := []string{"GOPROXY=off", "GONOPROXY=none", "GOSUMDB=off"}
	keys := []string{"GOMODCACHE", "GOCACHE", "GOPATH", "GOFLAGS"}
	out, err := exec.Command("go", append([]string{"env"}, keys...)...).Output()
	if err != nil {
		return env // The fixture build reports an unavailable Go tool or cache.
	}
	for i, value := range strings.SplitN(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n", len(keys)+1) {
		if i < len(keys) && value != "" {
			env = append(env, keys[i]+"="+value)
		}
	}
	return env
}

// Main isolates the process and runs the package's tests. Each setup function
// runs after isolation and before the tests, for what one package needs
// beyond it.
func Main(m *testing.M, setup ...func()) {
	inherited := os.Getenv(marker)
	if err := isolate(inherited); err != nil {
		fmt.Fprintln(os.Stderr, "isolate tests:", err)
		os.Exit(1)
	}
	for _, prepare := range setup {
		prepare()
	}
	// A child keeps what its parent test set, which may be a directory of
	// that test's own, so only the first process is checked.
	if err := confined(); err != nil && inherited == "" {
		fmt.Fprintln(os.Stderr, "isolate tests:", err)
		os.Exit(1)
	}
	code := m.Run()
	if inherited == "" {
		_ = os.RemoveAll(dir) // a leftover temporary directory is harmless
	}
	os.Exit(code)
}

func isolate(inherited string) error {
	if inherited != "" {
		// A process started by a test keeps the environment that test gave it.
		dir = inherited
		return nil
	}
	made, err := os.MkdirTemp("", "ax-test-")
	if err != nil {
		return err
	}
	// macOS temporary directories sit behind a symbolic link, and tests
	// compare resolved paths.
	if dir, err = filepath.EvalSymlinks(made); err != nil {
		return err
	}
	values := map[string]string{marker: dir, "HOME": filepath.Join(dir, "home"), "USERPROFILE": filepath.Join(dir, "home"), "GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1"}
	for _, name := range located {
		values[name] = filepath.Join(dir, strings.ToLower(name))
	}
	for name, value := range values {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	for _, name := range cleared {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	return os.MkdirAll(values["HOME"], 0o700)
}

// confined reports what, if anything, still leads outside the test directory.
func confined() error {
	home, err := os.UserHomeDir()
	if err != nil || dir == "" || !strings.HasPrefix(home, dir) {
		return fmt.Errorf("home = %q, %v; want it under the test directory %q", home, err, dir)
	}
	for _, name := range located {
		if value := os.Getenv(name); !strings.HasPrefix(value, dir) {
			return fmt.Errorf("%s = %q is outside the test directory %q", name, value, dir)
		}
	}
	return nil
}

// Check fails the test when the process is not confined: Main was not called,
// or something moved a location back.
func Check(t testing.TB) {
	t.Helper()
	if err := confined(); err != nil {
		t.Fatal(err)
	}
}

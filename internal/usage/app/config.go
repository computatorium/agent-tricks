// Package app wires the usage packages into a Session and runs the
// ax usage subcommands outside the dashboard. The dashboard (package dash) shares
// the Session so both read the same logs, accounts and prices.
package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"agenttricks/internal/settings"
	"agenttricks/internal/usage"
)

// Config is everything Open needs. Every external thing is injectable; the
// zero value of an injectable field means the real one.
type Config struct {
	Home      string                       // os.UserHomeDir
	Has       func(string) bool            // lookup variable presence without using its value
	Env       func(string) string          // os.Getenv
	GOOS      string                       // runtime.GOOS
	LookPath  func(string) (string, error) // exec.LookPath
	CacheDir  string                       // usage.CacheDir()
	ResetPath string                       // usage.GiftedResetPath()
	Client    *http.Client                 // refuses redirects, 8 s timeout
	Run       func(ctx context.Context, argv []string) ([]byte, error)
	Now       func() time.Time // time.Now

	// Logins lists the accounts made with ax account; nil reads the real
	// registry. Tests pass a fake so none touches the machine's.
	Logins Logins

	Offline  bool // make no request and read no credential
	UseCache bool
	LiveScan bool // track current log writes between full dashboard scans

	// The usage.* and models.* settings in typed form; see WithSettings.
	Harnesses  []string
	Dirs, Keys string // usage.dirs and usage.keys as written
	Accounts   bool
	Poll       time.Duration
	Budgets    usage.BudgetConfig
	StaleAfter time.Duration // models.stale_after: the age of prices
	// FactsStaleAfter is usage.stale_after: the age of provider and plan facts.
	FactsStaleAfter time.Duration
}

// Logins is the account registry as usage reads it.
type Logins interface {
	// UsageDirs lists, by harness, the account directories to read.
	UsageDirs() (map[string][]string, error)
	// Nicknames names each of those directories.
	Nicknames() (map[string]string, error)
}

// userOnly are the settings whose values choose which environment variables
// are sent to provider hosts and which directories are read as accounts. A
// project's own config file must not be able to set them, or a cloned
// repository could send any variable to a provider.
var userOnly = []string{"usage.dirs", "usage.keys"}

// WithSettings returns c with the option fields taken from the settings.
// usage.dirs and usage.keys come from the user-level config only; when that
// cannot be read, c keeps the values it had.
func (c Config) WithSettings(cfg settings.Config) Config {
	c.Harnesses = cfg.OptionList("usage.harnesses")
	if user, err := settings.LoadUser(cfg.Profile, "", ""); err == nil {
		c.Dirs, c.Keys = user.Option("usage.dirs"), user.Option("usage.keys")
	}
	c.Accounts = cfg.Option("usage.accounts") == "on"
	c.Poll = cfg.OptionDuration("usage.poll")
	c.StaleAfter = cfg.OptionDuration("models.stale_after")
	c.FactsStaleAfter = cfg.OptionDuration("usage.stale_after")
	c.Budgets = usage.BudgetConfig{
		Limits: map[usage.BudgetPeriod]float64{},
		// A value that does not parse is rejected when it is written, so the
		// fallback applies only to a hand-edited file.
		WarnPercent: cfg.OptionInt("usage.budget.warn"),
	}
	c.Budgets.Basis = usage.BudgetPaid
	if cfg.Option("usage.budget.basis") == string(usage.BudgetValue) {
		c.Budgets.Basis = usage.BudgetValue
	}
	for _, period := range usage.BudgetPeriods() {
		c.Budgets.Limits[period] = float64(cfg.OptionInt("usage.budget." + string(period)))
	}
	return c
}

// withDefaults fills the injectable fields with the real ones.
func (c Config) withDefaults() (Config, error) {
	if c.Home == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return c, fmt.Errorf("find the home directory: %w", err)
		}
		c.Home = home
	}
	if c.Has == nil {
		c.Has = func(name string) bool { _, ok := os.LookupEnv(name); return ok }
	}
	if c.Env == nil {
		c.Env = os.Getenv
	}
	if c.GOOS == "" {
		c.GOOS = runtime.GOOS
	}
	if c.LookPath == nil {
		c.LookPath = exec.LookPath
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.UseCache && c.CacheDir == "" {
		dir, err := usage.CacheDir()
		if err != nil {
			return c, err
		}
		c.CacheDir = dir
	}
	if c.ResetPath == "" {
		path, err := usage.GiftedResetPath()
		if err != nil {
			return c, err
		}
		c.ResetPath = path
	}
	return c, nil
}

// withLookPath is LookPath, or the real one when it is not set.
func (c Config) withLookPath() func(string) (string, error) {
	if c.LookPath != nil {
		return c.LookPath
	}
	return exec.LookPath
}

// IgnoredProjectSettings names the user-only settings that cfg, the merged
// configuration, sets to something other than the user-level value. Those
// values are ignored; callers warn about them.
func IgnoredProjectSettings(cfg settings.Config) []string {
	user, err := settings.LoadUser(cfg.Profile, "", "")
	if err != nil {
		return nil
	}
	var ignored []string
	for _, key := range userOnly {
		if merged := cfg.Option(key); merged != "" && merged != user.Option(key) {
			ignored = append(ignored, key)
		}
	}
	return ignored
}

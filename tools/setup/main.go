package main

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/filelock"
	"agenttricks/internal/host"
	"agenttricks/internal/process"
)

const buildTimeout = 5 * time.Minute

func main() {
	if err := setup(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "setup:", err)
		os.Exit(1)
	}
}
func setup(args []string) error {
	return runSetup(args, host.IntegrationLocation.InstallForSetup)
}

const usageText = "use go run ./tools/setup install|update|uninstall [--bin-dir PATH] [--keep-config] [--delete-backups] [--delete-accounts]"

// setupOptions is what the command line asked for.
type setupOptions struct {
	action, dir, name, path string
	state                   stateOptions
}

func parseSetupArgs(args []string) (setupOptions, error) {
	opts := setupOptions{action: "install", name: "ax"}
	if len(args) > 0 {
		opts.action, args = args[0], args[1:]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return opts, err
	}
	opts.dir = filepath.Join(home, ".local", "bin")
	if runtime.GOOS == "windows" {
		opts.dir = filepath.Join(home, "go", "bin")
		opts.name += ".exe"
	}
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.StringVar(&opts.dir, "bin-dir", opts.dir, "binary directory")
	flags.BoolVar(&opts.state.keepConfig, "keep-config", false, "keep your ax settings file on uninstall")
	flags.BoolVar(&opts.state.deleteBackups, "delete-backups", false, "also delete reset backups on uninstall")
	flags.BoolVar(&opts.state.deleteAccounts, "delete-accounts", false, "also delete the account directories ax account made on uninstall")
	if err = flags.Parse(args); err != nil {
		return opts, err
	}
	if flags.NArg() != 0 {
		return opts, errors.New("unexpected positional arguments")
	}
	if opts.action != "install" && opts.action != "update" && opts.action != "uninstall" {
		return opts, errors.New(usageText)
	}
	if opts.dir, err = filepath.Abs(opts.dir); err != nil {
		return opts, fmt.Errorf("resolve %s: %w", opts.dir, err)
	}
	opts.path = filepath.Join(opts.dir, opts.name)
	return opts, nil
}

func runSetup(args []string, install func(host.IntegrationLocation, string) ([]string, error)) error {
	if len(args) > 0 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(os.Stdout, "go run ./tools/setup install|update|uninstall [--bin-dir PATH] [--keep-config] [--delete-backups] [--delete-accounts]")
		return nil
	}
	opts, err := parseSetupArgs(args)
	if err != nil {
		return err
	}
	state, err := host.IntegrationStateDir()
	if err != nil {
		return err
	}
	report := newReporter()
	var guard *os.File
	err = report.step("Waiting for another setup to finish", "", func() (err error) {
		guard, err = acquireSetupLock(state)
		return err
	})
	if err != nil {
		return err
	}
	defer guard.Close()
	journal := filepath.Join(state, "setup-transaction.json")
	if err := recoverSetup(journal); err != nil {
		return fmt.Errorf("recover interrupted setup: %w", err)
	}
	_, err = os.Lstat(opts.path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect %s: %w", opts.path, err)
	}
	if exists {
		info, err := buildinfo.ReadFile(opts.path)
		if err != nil || info.Path != "agenttricks/cmd/ax" {
			return fmt.Errorf("%s belongs to another program", opts.path)
		}
	}
	if opts.action == "uninstall" {
		return uninstall(report, guard, state, journal, opts.path, exists, opts.state)
	}
	return installBinary(report, opts, state, journal, install)
}

func acquireSetupLock(state string) (*os.File, error) {
	for {
		if err := os.MkdirAll(state, 0700); err != nil {
			return nil, fmt.Errorf("create %s: %w", state, err)
		}
		guard, err := filelock.AcquireRemovableContext(context.Background(), filepath.Join(state, "setup.lock"))
		if !errors.Is(err, os.ErrNotExist) {
			return guard, err
		}
		// Uninstall may remove the empty directory before the lock is opened.
	}
}

// installBinary builds ax into a staging directory and applies the setup transaction.
func installBinary(report *reporter, opts setupOptions, state, journal string, install func(host.IntegrationLocation, string) ([]string, error)) error {
	if err := recordCreatedBinDir(state, opts.dir); err != nil {
		return err
	}
	if err := os.MkdirAll(opts.dir, 0755); err != nil {
		return fmt.Errorf("create %s: %w", opts.dir, err)
	}
	tmp, err := os.MkdirTemp(opts.dir, ".ax-install-*")
	if err != nil {
		return fmt.Errorf("stage the build in %s: %w", opts.dir, err)
	}
	defer os.RemoveAll(tmp)
	candidate := filepath.Join(tmp, opts.name)
	if err := report.step("Building ax", "Built ax", func() error { return buildAX(candidate) }); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("find the working directory: %w", err)
	}
	var changes []setupChange
	var skipped []skip
	if err := report.step("Checking harnesses", "", func() (err error) {
		changes, skipped, err = planSetup(cwd, opts.action)
		return err
	}); err != nil {
		return err
	}
	for _, s := range skipped {
		report.warn("skipped " + s.host + ": " + s.reason)
		if s.hint != "" {
			report.hint(s.hint)
		}
	}
	if err := applySetup(report, journal, opts.path, candidate, changes, install); err != nil {
		return err
	}
	report.ok("Installed " + opts.path)
	if hint := installedPathHint(opts.name, opts.path); hint != "" {
		report.hint(hint)
	}
	return nil
}

func buildAX(output string) error {
	buildCtx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	c := process.Command(buildCtx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", output, "./cmd/ax")
	// GOTOOLCHAIN=local builds with the installed Go instead of downloading a pinned one.
	c.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off", "GOEXPERIMENT=", "GOENV=off", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "GOAMD64=v1", "GOARM64=v8.0")
	// The compiler's output is held back so it does not tear through the
	// spinner, and shown in full when the build fails.
	var compiler bytes.Buffer
	c.Stdout, c.Stderr = &compiler, &compiler
	err := process.Start(c)
	if err == nil {
		err = process.Wait(buildCtx, c)
	}
	if err != nil {
		return fmt.Errorf("build ax: %w\n%s", err, bytes.TrimSpace(compiler.Bytes()))
	}
	return nil
}

// Remove integrations, selected state and the installed binary while holding
// the setup lock. A waiting install may begin as soon as its path is unlinked.
func uninstall(report *reporter, guard *os.File, state, journal, path string, exists bool, opts stateOptions) error {
	var errs []error
	for _, h := range host.List() {
		removed, err := host.Remove(h.Name, "")
		for _, path := range removed {
			report.ok("Removed " + path)
		}
		errs = append(errs, err)
	}
	errs = append(errs, removeAxState(opts))
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if exists {
		if err := os.Remove(path); err != nil {
			return err
		}
		report.ok("Removed " + path)
	}
	if err := os.Remove(path + ".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := removeCreatedBinDir(state); err != nil {
		return err
	}
	for _, name := range []string{journal, guard.Name()} {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := guard.Close(); err != nil {
		return err
	}
	return host.CleanEmptyStateDirs()
}

const createdBinMarker = "setup-created-bin-dir"

// recordCreatedBinDir notes which directories setup is about to create for the binary, so
// uninstall can remove them again, and only while they are empty.
func recordCreatedBinDir(state, dir string) error {
	var missing []string
	for {
		if _, err := os.Lstat(dir); err == nil || filepath.Dir(dir) == dir {
			break
		}
		missing = append([]string{dir}, missing...)
		dir = filepath.Dir(dir)
	}
	if len(missing) == 0 {
		return nil
	}
	return os.WriteFile(filepath.Join(state, createdBinMarker), []byte(strings.Join(missing, "\n")), 0600)
}

func removeCreatedBinDir(state string) error {
	marker := filepath.Join(state, createdBinMarker)
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, dir := range slices.Backward(strings.Split(string(data), "\n")) {
		// os.Remove refuses a directory that still has content, which is the safe outcome.
		if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) && !dirHasEntries(dir) {
			return err
		}
	}
	return os.Remove(marker)
}

func dirHasEntries(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) != 0
}

func installedPathHint(name, path string) string {
	active, err := exec.LookPath(name)
	if err != nil {
		return fmt.Sprintf("Add %q to PATH to use this installation.", filepath.Dir(path))
	}
	installed, installedErr := os.Stat(path)
	resolved, resolvedErr := os.Stat(active)
	if installedErr == nil && resolvedErr == nil && os.SameFile(installed, resolved) {
		return ""
	}
	return fmt.Sprintf("PATH currently selects %q. Put %q first on PATH or run %q directly.", active, filepath.Dir(path), path)
}

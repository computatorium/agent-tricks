package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/filelock"
	"agenttricks/internal/host"
)

func isolatedHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	for _, key := range []string{"AX_STATE_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "PI_CODING_AGENT_DIR", "CLAUDE_CONFIG_DIR",
		"OPENCODE_CONFIG_DIR", "HERMES_HOME", "LOCALAPPDATA"} {
		t.Setenv(key, "")
	}
	t.Setenv("AX_CONFIG_HOME", filepath.Join(home, "ax-config"))
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config, 0755); err != nil {
		t.Fatal(err)
	}
	return home
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		data := ""
		if d.Type().IsRegular() {
			bytes, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			data = string(bytes)
		}
		files[path] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestPlanSetupSkipsAHostInTheWayInsteadOfFailing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell shims")
	}
	home := isolatedHome(t)
	shims := filepath.Join(home, "shims")
	for _, name := range []string{"codex", "pi"} {
		if err := os.MkdirAll(shims, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shims, name), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", shims)
	unmanaged := filepath.Join(home, ".pi", "agent", "skills", "ax", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(unmanaged), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unmanaged, []byte("someone else's skill"), 0644); err != nil {
		t.Fatal(err)
	}
	changes, skipped, err := planSetup(home, "install")
	if err != nil {
		t.Fatalf("plan failed instead of skipping: %v", err)
	}
	var planned []string
	for _, change := range changes {
		planned = append(planned, change.Target.Host)
	}
	// Desktop apps on the machine running the test may add hosts, so check only these two.
	if !slices.Contains(planned, "codex") || slices.Contains(planned, "pi") || len(skipped) != 1 {
		t.Fatalf("planned %v, skipped %v; want codex planned and pi skipped", planned, skipped)
	}
}

func TestUninstallLeavesNoTrace(t *testing.T) {
	home := isolatedHome(t)
	before := tree(t, home)
	state, err := host.IntegrationStateDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := recordCreatedBinDir(state, bin); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bin, "ax")
	if err := os.WriteFile(path, []byte("binary"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude", "pi"} {
		if _, err := host.Install(name, ""); err != nil {
			t.Fatal(err)
		}
	}
	guard, err := acquireSetupLock(state)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	if err := uninstall(newReporter(), guard, state, filepath.Join(state, "setup-transaction.json"), path, true, stateOptions{}); err != nil {
		t.Fatal(err)
	}
	after := tree(t, home)
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("left behind: %s", p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			t.Errorf("removed something ax did not create: %s", p)
		}
	}
}

func TestUninstallKeepsSetupLockUntilJournalIsRemoved(t *testing.T) {
	isolatedHome(t)
	state, err := host.IntegrationStateDir()
	if err != nil {
		t.Fatal(err)
	}
	guard, err := acquireSetupLock(state)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	journal := filepath.Join(state, "setup-transaction.json")
	if err := os.Mkdir(journal, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(journal, "keep"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := uninstall(newReporter(), guard, state, journal, "", false, stateOptions{}); err == nil {
		t.Fatal("expected journal cleanup to fail")
	}
	if held, err := filelock.Held(guard.Name()); err != nil || !held {
		t.Fatalf("failed journal cleanup released setup lock: held=%t, err=%v", held, err)
	}
}

func TestReplaceBinaryOverAnExistingFile(t *testing.T) {
	dir := t.TempDir()
	binary, candidate := filepath.Join(dir, "ax"), filepath.Join(dir, "new")
	for path, data := range map[string]string{binary: "old", candidate: "new"} {
		if err := os.WriteFile(path, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := replaceBinary(candidate, binary); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(binary); err != nil || string(data) != "new" {
		t.Fatalf("binary = %q, %v", data, err)
	}
	if _, err := os.Stat(binary + ".old"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old copy remains: %v", err)
	}
}

func TestUninstallStateKeepsResetBackupsUnlessAsked(t *testing.T) {
	home := isolatedHome(t)
	t.Setenv("AX_CACHE_DIR", filepath.Join(home, "ax-cache"))
	state := filepath.Join(home, "ax-state")
	t.Setenv("AX_STATE_DIR", state)
	backup := filepath.Join(state, "reset", "20260101T000000Z")
	if err := os.MkdirAll(backup, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"20260101T000000Z","created":"2026-01-01T00:00:00Z","items":[{"original":"/x","stored":"files/0"}]}`
	if err := os.WriteFile(filepath.Join(backup, "manifest.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(state, "hook"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := removeAxState(stateOptions{keepConfig: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(backup, "manifest.json")); err != nil {
		t.Fatalf("reset backup was deleted without --delete-backups: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "hook")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hook state remains: %v", err)
	}
	if err := removeAxState(stateOptions{keepConfig: true, deleteBackups: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup remains after --delete-backups: %v", err)
	}
}

func TestParseSetupArgsTakesUninstallFlags(t *testing.T) {
	isolatedHome(t)
	opts, err := parseSetupArgs([]string{"uninstall", "--keep-config", "--delete-backups", "--delete-accounts"})
	if err != nil || !opts.state.keepConfig || !opts.state.deleteBackups || !opts.state.deleteAccounts || opts.action != "uninstall" {
		t.Fatalf("opts = %+v, %v", opts, err)
	}
}

func TestInstallUpgradesAnUnmodifiedOlderIntegration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell shims")
	}
	home := isolatedHome(t)
	shims := filepath.Join(home, "shims")
	if err := os.MkdirAll(shims, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shims, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shims)
	if _, err := host.Install("codex", ""); err != nil {
		t.Fatal(err)
	}
	ageIntegration(t, filepath.Join(home, ".codex", "skills", "ax"))
	tests := []struct {
		name     string
		modified bool
		upgrade  bool
	}{
		{name: "unmodified older files are upgraded", upgrade: true},
		{name: "files the user edited are skipped", modified: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.modified {
				skill := filepath.Join(home, ".codex", "skills", "ax", "SKILL.md")
				if err := os.WriteFile(skill, []byte("my own notes"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			changes, skipped, err := planSetup(home, "install")
			if err != nil {
				t.Fatal(err)
			}
			upgraded := slices.ContainsFunc(changes, func(c setupChange) bool { return c.Target.Host == "codex" && c.Backup != nil })
			skippedCodex := slices.ContainsFunc(skipped, func(s skip) bool { return s.host == "codex" })
			if upgraded != test.upgrade || skippedCodex == test.upgrade {
				t.Fatalf("changes %+v, skipped %+v; want upgrade %v", changes, skipped, test.upgrade)
			}
		})
	}
}

// ageIntegration makes the installed integration look written by an older ax:
// its skill differs from the current one and its receipt records that content.
func ageIntegration(t *testing.T, dir string) {
	t.Helper()
	old := []byte("an older ax skill\n")
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), old, 0644); err != nil {
		t.Fatal(err)
	}
	receiptPath := filepath.Join(dir, ".ax-install.json")
	data, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(data, &receipt); err != nil {
		t.Fatal(err)
	}
	digests, _ := receipt["sha256"].(map[string]any)
	for key := range digests {
		if strings.HasSuffix(key, "SKILL.md") {
			digests[key] = fmt.Sprintf("%x", sha256.Sum256(old))
		}
	}
	if data, err = json.Marshal(receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(receiptPath, data, 0644); err != nil {
		t.Fatal(err)
	}
}

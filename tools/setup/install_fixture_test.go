package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"agenttricks/internal/host"
)

func TestSetupManagedIntegrations(t *testing.T) {
	if bin := os.Getenv("AX_FIXTURE_INTERRUPTED_SETUP_BIN"); bin != "" {
		err := runSetup([]string{"update", "--bin-dir", bin}, func(location host.IntegrationLocation, stage string) ([]string, error) {
			if location.Host == "pi" {
				os.Exit(73)
			}
			return location.InstallForSetup(stage)
		})
		t.Fatalf("interruption hook was not called: %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("setup fixture uses POSIX shell shims")
	}
	compiled := filepath.Join(t.TempDir(), "ax")
	build := exec.Command("go", "build", "-o", compiled, "./cmd/ax")
	build.Env = append(os.Environ(), buildEnv...)
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture ax: %v\n%s", err, output)
	}
	newFixture := func(t *testing.T) (bin, pi, codex string) {
		t.Helper()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Chdir(root)
		t.Setenv("AX_STATE_DIR", filepath.Join(root, "ax-state"))
		t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
		t.Setenv("HOME", root)
		t.Setenv("USERPROFILE", root)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
		t.Setenv("AX_CONFIG_HOME", filepath.Join(root, "ax-config"))
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("OPENCODE_CONFIG_DIR", "")
		t.Setenv("CODEX_HOME", "relative-codex")
		codex = filepath.Join(root, "relative-codex", "skills", "ax")
		t.Setenv("AX_FIXTURE_BUILD_ARTIFACT", compiled)
		pi = filepath.Join(root, "custom-pi")
		t.Setenv("PI_CODING_AGENT_DIR", pi)
		shims := filepath.Join(root, "shims")
		bin = filepath.Join(root, "installed")
		writeSetupFixture(t, filepath.Join(shims, "go"), []byte(`#!/bin/sh
while [ "$#" -gt 0 ]; do
    if [ "$1" = "-o" ]; then
        shift
        exec /bin/cp "$AX_FIXTURE_BUILD_ARTIFACT" "$1"
    fi
    shift
done
exit 9
`), 0755)
		for _, name := range []string{"codex", "pi", "ax"} {
			writeSetupFixture(t, filepath.Join(shims, name), []byte("#!/bin/sh\nexit 0\n"), 0755)
		}
		t.Setenv("PATH", shims)
		existing, err := os.ReadFile(compiled)
		if err != nil {
			t.Fatal(err)
		}
		writeSetupFixture(t, filepath.Join(bin, "ax"), existing, 0755)
		return bin, pi, codex
	}
	for _, name := range []string{"legacy-skill-only", "missing-current-extension"} {
		t.Run(name, func(t *testing.T) {
			bin, pi, _ := newFixture(t)
			if _, err := host.Install("pi", ""); err != nil {
				t.Fatal(err)
			}
			extension := filepath.Join(pi, "extensions", "ax.ts")
			if err := os.Remove(extension); err != nil {
				t.Fatal(err)
			}
			if name == "legacy-skill-only" {
				skill, err := os.ReadFile(filepath.Join(pi, "skills", "ax", "SKILL.md"))
				if err != nil {
					t.Fatal(err)
				}
				legacy := fmt.Sprintf(`{"host":"pi","sha256":{"ax/SKILL.md":"%x"}}`, sha256.Sum256(skill))
				writeSetupFixture(t, filepath.Join(pi, "skills", "ax", ".ax-install.json"), []byte(legacy), 0644)
			}
			old, err := os.Stat(filepath.Join(bin, "ax"))
			if err != nil {
				t.Fatal(err)
			}
			if err := setup([]string{"update", "--bin-dir", bin}); err != nil {
				t.Fatal(err)
			}
			replacement, err := os.Stat(filepath.Join(bin, "ax"))
			if err != nil || os.SameFile(old, replacement) {
				t.Fatalf("update did not publish a replacement binary: %v", err)
			}
			if status, err := host.Probe("pi"); err != nil || !status.SkillInstalled {
				t.Fatalf("Pi bundle was not restored: %+v, %v", status, err)
			}
		})
	}
	t.Run("relative-rollback", func(t *testing.T) {
		bin, pi, codex := newFixture(t)
		if _, err := host.Install("codex", ""); err != nil {
			t.Fatal(err)
		}
		receipt, err := os.ReadFile(filepath.Join(codex, ".ax-install.json"))
		if err != nil {
			t.Fatal(err)
		}
		receipt = append(receipt, ' ')
		writeSetupFixture(t, filepath.Join(codex, ".ax-install.json"), receipt, 0644)
		skill, err := os.ReadFile(filepath.Join(codex, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		failure := errors.New("simulated late Pi failure")
		err = runSetup([]string{"update", "--bin-dir", bin}, func(location host.IntegrationLocation, stage string) ([]string, error) {
			if location.Host == "pi" {
				return nil, failure
			}
			return location.InstallForSetup(stage)
		})
		if !errors.Is(err, failure) {
			t.Fatalf("wanted later Pi failure, got %v", err)
		}
		for path, before := range map[string][]byte{"SKILL.md": skill, ".ax-install.json": receipt} {
			current, err := os.ReadFile(filepath.Join(codex, path))
			if err != nil || !bytes.Equal(current, before) {
				t.Errorf("rollback changed %s: %v", path, err)
			}
		}
		if _, err := os.Stat(pi); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Pi target remains after failure: %v", err)
		}
	})
	t.Run("publish-failure-rollback", func(t *testing.T) {
		bin, _, codex := newFixture(t)
		if _, err := host.Install("codex", ""); err != nil {
			t.Fatal(err)
		}
		ageSetupFixture(t, codex, "ax/SKILL.md", filepath.Join(codex, "SKILL.md"))
		before := setupFixtureBytes(t, codex, ".ax-install.json", "SKILL.md")
		err := runSetup([]string{"update", "--bin-dir", bin}, func(location host.IntegrationLocation, stage string) ([]string, error) {
			if location.Host == "codex" {
				executable := filepath.Join(bin, "ax")
				if err := os.Rename(executable, executable+".held"); err != nil {
					t.Fatal(err)
				}
				writeSetupFixture(t, filepath.Join(executable, "foreign.txt"), []byte("other process"), 0600)
			}
			return location.InstallForSetup(stage)
		})
		if err == nil {
			t.Fatal("setup published over a foreign directory")
		}
		after := setupFixtureBytes(t, codex, ".ax-install.json", "SKILL.md")
		for name, contents := range before {
			if !bytes.Equal(contents, after[name]) {
				t.Fatalf("failed publish did not restore %s", name)
			}
		}
		foreign := setupFixtureBytes(t, filepath.Join(bin, "ax"), "foreign.txt")
		if string(foreign["foreign.txt"]) != "other process" {
			t.Fatal("failed publish changed foreign destination")
		}
		requireNoSetupJournal(t)
	})

	t.Run("uninstall-previous-override", func(t *testing.T) {
		bin, pi, _ := newFixture(t)
		if _, err := host.Install("pi", ""); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PI_CODING_AGENT_DIR", "")
		if err := setup([]string{"uninstall", "--bin-dir", bin}); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{filepath.Join(bin, "ax"), filepath.Join(pi, "extensions", "ax.ts"),
			filepath.Join(pi, "skills", "ax", "SKILL.md"), filepath.Join(pi, "skills", "ax", ".ax-install.json")} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s remains after uninstall: %v", path, err)
			}
		}
		t.Setenv("PI_CODING_AGENT_DIR", pi)
		if err := setup([]string{"install", "--bin-dir", bin}); err != nil {
			t.Fatalf("reinstall after uninstall: %v", err)
		}
		for _, path := range []string{filepath.Join(bin, "ax"), filepath.Join(pi, "extensions", "ax.ts")} {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("reinstall did not restore %s: %v", path, err)
			}
		}
	})
	t.Run("foreign-concurrent-install", func(t *testing.T) {
		bin, _, codex := newFixture(t)
		var foreign map[string][]byte
		err := runSetup([]string{"update", "--bin-dir", bin}, func(location host.IntegrationLocation, stage string) ([]string, error) {
			if location.Host == "codex" {
				if out, err := exec.Command(filepath.Join(bin, "ax"), "install", "codex").CombinedOutput(); err != nil {
					t.Fatalf("independent install: %v\n%s", err, out)
				}
				ageSetupFixture(t, codex, "ax/SKILL.md", filepath.Join(codex, "SKILL.md"))
				foreign = setupFixtureBytes(t, codex, ".ax-install.json", "SKILL.md")
			}
			return location.InstallForSetup(stage)
		})
		if err == nil || !strings.Contains(err.Error(), "changed before setup") || len(foreign) != 2 {
			t.Fatalf("wanted rejection of the foreign Codex bundle, got %v", err)
		}
		for name, before := range foreign {
			current, err := os.ReadFile(filepath.Join(codex, name))
			if err != nil || !bytes.Equal(before, current) {
				t.Fatalf("rollback changed foreign %s: %v", name, err)
			}
		}
		requireNoSetupJournal(t)
	})
	t.Run("interrupted-off-path-update", func(t *testing.T) {
		bin, pi, _ := newFixture(t)
		if err := os.Remove(filepath.Join(os.Getenv("PATH"), "pi")); err != nil {
			t.Fatal(err)
		}
		if _, err := host.Install("pi", ""); err != nil {
			t.Fatal(err)
		}
		extension := filepath.Join(pi, "extensions", "ax.ts")
		current := setupFixtureBytes(t, filepath.Dir(extension), filepath.Base(extension))[filepath.Base(extension)]
		ageSetupFixture(t, filepath.Join(pi, "skills", "ax"), "../extensions/ax.ts", extension)
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(executable, "-test.run=^TestSetupManagedIntegrations$")
		cmd.Env = append(os.Environ(), "AX_FIXTURE_INTERRUPTED_SETUP_BIN="+bin)
		out, err := cmd.CombinedOutput()
		var stopped *exec.ExitError
		if !errors.As(err, &stopped) || stopped.ExitCode() != 73 {
			t.Fatalf("interrupted update did not reach the removal boundary: %v\n%s", err, out)
		}
		if _, err := os.Stat(extension); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("interruption did not remove the old extension: %v", err)
		}
		t.Setenv("PI_CODING_AGENT_DIR", "")
		if err := setup([]string{"update", "--bin-dir", bin}); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(extension)
		if err != nil || !bytes.Equal(got, current) {
			t.Fatalf("retry failed to upgrade the off-PATH Pi bundle: %v", err)
		}
		requireNoSetupJournal(t)
		if stages, err := filepath.Glob(filepath.Join(bin, ".ax-install-*")); err != nil || len(stages) != 0 {
			t.Fatalf("setup left staging directories: %v, %v", stages, err)
		}
	})
	t.Run("all-registered-locations", func(t *testing.T) {
		bin, pi, _ := newFixture(t)
		locations := []string{pi, filepath.Join(t.TempDir(), "second-pi")}
		var current []byte
		for _, location := range locations {
			t.Setenv("PI_CODING_AGENT_DIR", location)
			if _, err := host.Install("pi", ""); err != nil {
				t.Fatal(err)
			}
			extension := filepath.Join(location, "extensions", "ax.ts")
			var err error
			current, err = os.ReadFile(extension)
			if err != nil {
				t.Fatal(err)
			}
			ageSetupFixture(t, filepath.Join(location, "skills", "ax"), "../extensions/ax.ts", extension)
		}
		if err := setup([]string{"update", "--bin-dir", bin}); err != nil {
			t.Fatal(err)
		}
		for _, location := range locations {
			extension := filepath.Join(location, "extensions", "ax.ts")
			got, err := os.ReadFile(extension)
			if err != nil || !bytes.Equal(got, current) {
				t.Errorf("%s was not upgraded: %v", location, err)
			}
			t.Setenv("PI_CODING_AGENT_DIR", location)
			if status, err := host.Probe("pi"); err != nil || !status.SkillInstalled {
				t.Errorf("%s is missing a valid candidate bundle: %+v, %v", location, status, err)
			}
		}
		requireNoSetupJournal(t)
	})
	t.Run("legacy-antigravity-update", func(t *testing.T) {
		bin, _, _ := newFixture(t)
		gemini := filepath.Join(os.Getenv("HOME"), ".gemini")
		legacy := filepath.Join(gemini, "antigravity-cli", "skills", "ax")
		current := filepath.Join(gemini, "config", "skills", "ax")
		if err := os.MkdirAll(current, 0755); err != nil {
			t.Fatal(err)
		}
		skill, reviewer := []byte("legacy skill"), []byte("legacy reviewer")
		writeSetupFixture(t, filepath.Join(legacy, "SKILL.md"), skill, 0644)
		writeSetupFixture(t, filepath.Join(gemini, "config", "agents", "ax-read-only-reviewer.md"), reviewer, 0644)
		receipt := fmt.Sprintf(`{"host":"agy","sha256":{"ax/SKILL.md":"%x","../../config/agents/ax-read-only-reviewer.md":"%x"}}`,
			sha256.Sum256(skill), sha256.Sum256(reviewer))
		writeSetupFixture(t, filepath.Join(legacy, ".ax-install.json"), []byte(receipt), 0644)
		if err := setup([]string{"update", "--bin-dir", bin}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(legacy, "SKILL.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy skill remained: %v", err)
		}
		status, err := host.Probe("agy")
		if err != nil || !status.SkillInstalled || status.SkillPath != filepath.Join(current, "SKILL.md") {
			t.Fatalf("active Antigravity skill = %+v, %v", status, err)
		}
		requireNoSetupJournal(t)
	})

	t.Run("preserve-edited-inactive-location", func(t *testing.T) {
		bin, pi, _ := newFixture(t)
		if _, err := host.Install("pi", ""); err != nil {
			t.Fatal(err)
		}
		skillDir := filepath.Join(pi, "skills", "ax")
		before := setupFixtureBytes(t, skillDir, "SKILL.md", ".ax-install.json")
		edited := append(before["SKILL.md"], []byte("\nEdited by the user.\n")...)
		writeSetupFixture(t, filepath.Join(skillDir, "SKILL.md"), edited, 0644)
		t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(t.TempDir(), "other-pi"))
		if err := setup([]string{"update", "--bin-dir", bin}); err == nil || !strings.Contains(err.Error(), "modified") {
			t.Fatalf("expected the owned file conflict, got %v", err)
		}
		after := setupFixtureBytes(t, skillDir, "SKILL.md", ".ax-install.json")
		if !bytes.Equal(edited, after["SKILL.md"]) || !bytes.Equal(before[".ax-install.json"], after[".ax-install.json"]) {
			t.Fatal("setup changed the edited skill or its ownership receipt")
		}
		requireNoSetupJournal(t)
	})

	t.Run("path-decoy", func(t *testing.T) {
		bin, _, _ := newFixture(t)
		installed := filepath.Join(bin, "ax")
		hint := installedPathHint("ax", installed)
		if !strings.Contains(hint, "PATH currently selects") || !strings.Contains(hint, installed) {
			t.Fatalf("missing decoy or direct executable guidance: %q", hint)
		}
		t.Setenv("PATH", bin)
		if hint := installedPathHint("ax", installed); hint != "" {
			t.Fatalf("PATH prefers the installed binary but hint was %q", hint)
		}
	})
}

func writeSetupFixture(t *testing.T, path string, contents []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, contents, mode); err != nil {
		t.Fatal(err)
	}
}

func setupFixtureBytes(t *testing.T, dir string, names ...string) map[string][]byte {
	t.Helper()
	data := make(map[string][]byte, len(names))
	for _, name := range names {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		data[name] = content
	}
	return data
}

func ageSetupFixture(t *testing.T, receiptDir, key, asset string) {
	t.Helper()
	const file = ".ax-install.json"
	var receipt map[string]json.RawMessage
	if err := json.Unmarshal(setupFixtureBytes(t, receiptDir, file)[file], &receipt); err != nil {
		t.Fatal(err)
	}
	var hashes map[string]string
	if err := json.Unmarshal(receipt["sha256"], &hashes); err != nil {
		t.Fatal(err)
	}
	if hashes[key] == "" {
		t.Fatalf("receipt is missing ownership for %s", key)
	}
	content, err := os.ReadFile(asset)
	if err != nil {
		t.Fatal(err)
	}
	content = append(content, []byte("\nOlder ax asset fixture.\n")...)
	hashes[key] = fmt.Sprintf("%x", sha256.Sum256(content))
	receipt["sha256"], err = json.Marshal(hashes)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	writeSetupFixture(t, asset, content, 0644)
	writeSetupFixture(t, filepath.Join(receiptDir, file), data, 0644)
}

func requireNoSetupJournal(t *testing.T) {
	t.Helper()
	state, err := host.IntegrationStateDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(state, "setup-transaction.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup transaction journal remains: %v", err)
	}
}

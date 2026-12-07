package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallFeatureGatesEveryHostSelector(t *testing.T) {
	for _, feature := range []string{`[feature]
"install.pi" = false
`, `[harness.pi.feature]
"install.pi" = false
`} {
		t.Run(strings.TrimSpace(feature), func(t *testing.T) {
			project := t.TempDir()
			isolate(t)
			t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(t.TempDir(), "pi"))
			// A private home keeps the other hosts' preflight checks isolated.
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "OPENCODE_CONFIG_DIR", "XDG_CONFIG_HOME"} {
				t.Setenv(key, "")
			}
			config := filepath.Join(project, ".ax")
			if err := os.Mkdir(config, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(config, "config.toml"), []byte(feature), 0600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"install", "pi"}, {"install", "--host", "pi"}, {"install", "all"}} {
				args = append(args, "--project", project, "--dry-run")
				if err := runCLI(context.Background(), args, io.Discard, io.Discard); err == nil || !strings.Contains(said(err), "install.pi is disabled") {
					t.Errorf("%v = %v", args, err)
				}
			}
			if _, err := os.Stat(os.Getenv("PI_CODING_AGENT_DIR")); !os.IsNotExist(err) {
				t.Fatalf("Pi target touched: %v", err)
			}
		})
	}
}

func TestInstallSafelyUpgradesManagedBundle(t *testing.T) {
	for _, edited := range []bool{false, true} {
		t.Run(fmt.Sprintf("edited=%t", edited), func(t *testing.T) {
			call := testCLI(t)
			base := os.Getenv("PI_CODING_AGENT_DIR")
			if err := os.MkdirAll(base, 0700); err != nil {
				t.Fatal(err)
			}
			commandOutput(t, call, "install", "pi")
			skill := filepath.Join(base, "skills", "ax", "SKILL.md")
			plugin := filepath.Join(base, "extensions", "ax.ts")
			receipt := filepath.Join(filepath.Dir(skill), ".ax-install.json")
			read := func(path string) []byte {
				t.Helper()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			current := read(skill)
			old := []byte("older fixture skill")
			manifest := bytes.Replace(read(receipt), fmt.Appendf(nil, "%x", sha256.Sum256(current)), fmt.Appendf(nil, "%x", sha256.Sum256(old)), 1)
			write(receipt, manifest)
			write(skill, old)
			if edited {
				write(plugin, []byte("user extension"))
			}
			before := read(plugin)
			_, err := call("install", "pi")
			if edited {
				if err == nil || !bytes.Equal(read(plugin), before) || !bytes.Equal(read(skill), old) || !bytes.Equal(read(receipt), manifest) {
					t.Fatal("partly modified bundle changed", err)
				}
			} else if err != nil || !bytes.Equal(read(skill), current) {
				t.Fatal("managed bundle did not upgrade", err)
			}
		})
	}
}

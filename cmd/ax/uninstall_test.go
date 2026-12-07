package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/usage"
)

// plantAxFiles creates one file of every kind ax leaves outside the harnesses
// and returns them keyed by what they are.
func plantAxFiles(t *testing.T) map[string]string {
	t.Helper()
	state, cache, config := os.Getenv("AX_STATE_DIR"), os.Getenv("AX_CACHE_DIR"), os.Getenv("AX_CONFIG_HOME")
	usageDir, err := usage.CacheDir()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"research":  filepath.Join(cache, "research", "index.json"),
		"evidence":  filepath.Join(cache, "evidence", "scores.json"),
		"inventory": filepath.Join(cache, "0123abcd.json"),
		"usage":     filepath.Join(usageDir, usage.EventsCacheName),
		"run":       filepath.Join(state, strings.Repeat("a", 32), "state.json"),
		"awake":     filepath.Join(state, "awake", "state.json"),
		"backup":    filepath.Join(state, "reset", "20260101T000000Z", "manifest.json"),
		"config":    filepath.Join(config, "config.toml"),
	}
	for name, path := range files {
		content := "x"
		if name == "backup" {
			content = `{"id":"20260101T000000Z","items":[{"original":"/a","stored":"files/0"}]}`
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestPartialUninstallKeepsState(t *testing.T) {
	call := testCLI(t)
	files := plantAxFiles(t)
	if _, err := call("uninstall", "--host", "codex"); err != nil {
		t.Fatal(err)
	}
	for name, path := range files {
		if !exists(path) {
			t.Errorf("partial uninstall removed %s", name)
		}
	}
}

func TestFullUninstallRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		args []string
		kept []string
	}{
		{"default keeps backups", []string{"uninstall"}, []string{"backup"}},
		{"explicit all keeps backups", []string{"uninstall", "all"}, []string{"backup"}},
		{"keep-config", []string{"uninstall", "--keep-config", "--delete-backups"}, []string{"config"}},
		{"everything", []string{"uninstall", "--delete-backups"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			call := testCLI(t)
			if _, err := call("install", "codex"); err != nil {
				t.Fatal(err)
			}
			files := plantAxFiles(t)
			out, err := call(tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			for name, path := range files {
				want := false
				for _, kept := range tc.kept {
					want = want || kept == name
				}
				if exists(path) != want {
					t.Errorf("%s: exists=%t, want %t", name, exists(path), want)
				}
			}
			if strings.Contains(strings.Join(tc.kept, " "), "backup") && !strings.Contains(out, "reset backup") {
				t.Errorf("no notice about kept backups: %q", out)
			}
			if len(tc.kept) == 0 {
				for _, name := range []string{"AX_STATE_DIR", "AX_CACHE_DIR", "AX_CONFIG_HOME", "CODEX_HOME"} {
					if entries, _ := os.ReadDir(os.Getenv(name)); len(entries) != 0 {
						t.Errorf("%s still holds %v", name, entries)
					}
				}
			}
		})
	}
}

func TestUninstallDryRunPreviewsAccountsAndChangesNothing(t *testing.T) {
	call := testCLI(t)
	registry := filepath.Join(os.Getenv("AX_CONFIG_HOME"), "accounts.json")
	if err := os.MkdirAll(filepath.Dir(registry), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := call("uninstall", "--dry-run", "--delete-accounts")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "will remove the account registry "+registry) {
		t.Errorf("the preview does not name the registry:\n%s", out)
	}
	if !exists(registry) {
		t.Error("a dry run removed the registry")
	}
	if out, err := call("uninstall", "--dry-run", "--host", "codex"); err != nil || strings.Contains(out, "account registry") {
		t.Errorf("a partial uninstall previews accounts: %q, %v", out, err)
	}
}

func TestUninstallTakesDeleteAccounts(t *testing.T) {
	for _, flag := range uninstallFlags {
		if flag.name == "delete-accounts" {
			return
		}
	}
	t.Error("ax uninstall has no --delete-accounts flag")
}

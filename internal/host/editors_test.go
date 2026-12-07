package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/hook"
)

func TestVSCodeWindowsHooksKeepUserConfiguration(t *testing.T) {
	for _, edited := range []bool{false, true} {
		name := "restore"
		if edited {
			name = "remove after user edit"
		}
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			setVSCodePlatform(t, "windows")
			old := hookBinary
			hookBinary = func() (string, error) { return `C:\User's ‘ax’ $home\ax hook run tools\ax.exe`, nil }
			t.Cleanup(func() { hookBinary = old })
			dir := t.TempDir()
			t.Setenv("COPILOT_HOME", dir)
			path := filepath.Join(dir, "hooks", "ax.json")
			const original = "{\n  \"version\": 1, \"hooks\": {\"agentStop\": [{\"powershell\": \"Write-Output hello\"}]}\n}\n"
			writeTestFile(t, path, original)
			ctx := t.Context()
			if _, err := InstallHooks(ctx, "vscode", []hook.Event{hook.EventStop}, false); err != nil {
				t.Fatal(err)
			}
			assertWindowsHook(t, path)
			if edited {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, path, strings.ReplaceAll(string(data), "hello", "changed"))
			}
			if _, err := RemoveHooks(ctx, "vscode", false); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if edited && (strings.Contains(string(data), "hook run") || !strings.Contains(string(data), "Write-Output changed")) {
				t.Fatalf("hook file after removal = %s, %v", data, err)
			}
			if !edited && string(data) != original {
				t.Fatalf("hook file after restore = %s", data)
			}
			if receipt, err := readHookReceipt("vscode"); err != nil || receipt != nil {
				t.Fatalf("receipt after removal = %v, %v", receipt, err)
			}
		})
	}
}

func TestVSCodeWindowsAdapterRemovesLegacyCommandReceipt(t *testing.T) {
	home := isolateHome(t)
	fakeAX(t)
	setVSCodePlatform(t, "linux")
	path := filepath.Join(home, ".copilot", "hooks", "ax.json")
	original := `{"hooks":{},"version":1}`
	writeTestFile(t, path, original)
	ctx := t.Context()
	if _, err := InstallHooks(ctx, "vscode", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	setVSCodePlatform(t, "windows")
	if _, err := RemoveHooks(ctx, "vscode", false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != original {
		t.Fatalf("legacy hook file after restore = %s, %v", data, err)
	}
}

func setVSCodePlatform(t *testing.T, goos string) {
	t.Helper()
	for i, adapter := range adapters {
		if adapter.Name == "vscode" {
			adapters[i] = vscodeAdapterFor(goos)
			t.Cleanup(func() { adapters[i] = adapter })
			return
		}
	}
	t.Fatal("VS Code adapter missing")
}

func assertWindowsHook(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int
		Hooks   map[string][]hookEntry
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	entries := doc.Hooks["agentStop"]
	const command = `& 'C:\User''s ‘‘ax’’ $home\ax hook run tools\ax.exe' hook run stop --host vscode`
	if doc.Version != 1 || len(entries) != 2 || entries[1] != (hookEntry{Type: "command", PowerShell: command, TimeoutSec: hookTimeoutSeconds}) {
		t.Fatalf("unexpected Windows hook config %s", data)
	}
	if got, err := HookStatus("vscode"); err != nil || !slices.Equal(got, []hook.Event{hook.EventStop}) {
		t.Fatalf("Windows hook status = %v, %v", got, err)
	}
}

func TestCursorDesktopSearchRunsPerPlatform(t *testing.T) {
	home := isolateHome(t)
	app := filepath.Join(home, "Applications", "Cursor.app")
	writeTestFile(t, filepath.Join(app, "Contents", "Resources", "app", "product.json"),
		`{"applicationName":"cursor","darwinBundleIdentifier":"com.todesktop.230313mzl4w4u92"}`)
	writeTestFile(t, filepath.Join(app, "Contents", "MacOS", "Cursor"), "binary")
	if got := locateCursorDesktopFor("darwin"); got == "" {
		t.Fatal("darwin search missed the editor in ~/Applications")
	}
	if got := locateCursorDesktopFor("plan9"); got != "" {
		t.Fatalf("unknown platform reported %q", got)
	}
}

func TestDesktopAppFindsHomeRelativeCandidates(t *testing.T) {
	home := isolateHome(t)
	exe := filepath.Join(home, "AppData", "Local", "Programs", "Zed", "Zed.exe")
	writeTestFile(t, exe, "binary")
	if got := desktopApp("/definitely/not/here", "~/AppData/Local/Programs/Zed/Zed.exe")(); got != exe {
		t.Fatalf("desktop app = %q, want %q", got, exe)
	}
	if got := desktopApp("/definitely/not/here")(); got != "" {
		t.Fatalf("missing app = %q", got)
	}
}

func TestHermesSkillDirHonoursHomeOverrideAndWindowsDefault(t *testing.T) {
	home := isolateHome(t)
	t.Setenv("HERMES_HOME", filepath.Join(home, "custom"))
	p, err := integrationPaths(mustAdapter(t, "hermes"), "")
	if err != nil || p.dir != filepath.Join(home, "custom", "skills") {
		t.Fatalf("override location = %q, %v", p.dir, err)
	}
	t.Setenv("HERMES_HOME", "")
	local := filepath.Join(home, "Local")
	t.Setenv("LOCALAPPDATA", local)
	if err := os.MkdirAll(filepath.Join(local, "hermes"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := hermesSkillDir(home); got != filepath.Join(local, "hermes", "skills") {
		t.Fatalf("windows default = %q", got)
	}
	if err := os.MkdirAll(filepath.Join(home, ".hermes"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := hermesSkillDir(home); got != filepath.Join(home, ".hermes", "skills") {
		t.Fatalf("~/.hermes must win when present, got %q", got)
	}
}

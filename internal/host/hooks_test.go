package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/hook"
)

func fakeAX(t *testing.T) {
	t.Helper()
	old := hookBinary
	hookBinary = func() (string, error) { return filepath.Join(string(filepath.Separator), "opt", "ax bin", "ax"), nil }
	t.Cleanup(func() { hookBinary = old })
}

// isolateHome points every directory ax writes under at a fresh temporary home that already has
// the user config directory, as a real home does.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := tempDir(t)
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	for _, key := range []string{"AX_STATE_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME",
		"PI_CODING_AGENT_DIR", "OPENCODE_CONFIG_DIR", "CURSOR_CONFIG_DIR", "COPILOT_HOME", "HERMES_HOME", "LOCALAPPDATA"} {
		t.Setenv(key, "")
	}
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config, 0755); err != nil {
		t.Fatal(err)
	}
	return home
}

type snapshotEntry struct {
	mode fs.FileMode
	data string
}

func snapshot(t *testing.T, root string) map[string]snapshotEntry {
	t.Helper()
	tree := map[string]snapshotEntry{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := snapshotEntry{mode: info.Mode().Type()}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry.data = string(data)
		}
		tree[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func sameTree(t *testing.T, before, after map[string]snapshotEntry) {
	t.Helper()
	for path, want := range before {
		if got, ok := after[path]; !ok || got != want {
			t.Errorf("%s changed: before %v, after %v (present %v)", path, want.mode, got.mode, ok)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("left behind: %s", path)
		}
	}
}

const messyClaudeSettings = `{
    "model":"opus",   "permissions": {"allow": ["Bash(ls)"]},
  "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "user-stop.sh"}]}]}
}
`

func TestHooksRoundTripRestoresFileExactly(t *testing.T) {
	cases := []struct {
		host, file, existing string
	}{
		{"claude", ".claude/settings.json", messyClaudeSettings},
		{"claude", ".claude/settings.json", ""},
		{"codex", ".codex/hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine"}]}]}}` + "\n"},
		{"codex", ".codex/hooks.json", ""},
		{"cursor", ".cursor/hooks.json", `{"version":1,"hooks":{"stop":[{"command":"./mine.sh"}]}}`},
		{"cursor", ".cursor/hooks.json", ""},
		{"pi", ".pi/agent/ax-hooks.json", `{"version":1,"hooks":{"input":[{"command":"mine"}]}}`},
		{"pi", ".pi/agent/ax-hooks.json", ""},
		{"opencode", ".config/opencode/ax-hooks.json", `{"version": 1, "hooks": {"session.idle": [{"command": "mine"}]}}` + "\n"},
		{"opencode", ".config/opencode/ax-hooks.json", ""},
		{"vscode", ".copilot/hooks/ax.json", `{"version":1,"hooks":{"agentStop":[{"type":"command","command":"mine"}]}}`},
		{"vscode", ".copilot/hooks/ax.json", ""},
	}
	for _, c := range cases {
		name := c.host + "/existing"
		if c.existing == "" {
			name = c.host + "/absent"
		}
		t.Run(name, func(t *testing.T) {
			fakeAX(t)
			home := isolateHome(t)
			path := filepath.Join(home, filepath.FromSlash(c.file))
			if c.existing != "" {
				writeTestFile(t, path, c.existing)
			}
			before := snapshot(t, home)
			events, note := HookSupport(c.host)
			if len(events) == 0 || note == "" {
				t.Fatalf("support = %v, %q", events, note)
			}
			dry, err := InstallHooks(context.Background(), c.host, events, true)
			if err != nil || len(dry) != len(events) {
				t.Fatalf("dry run = %v, %v", dry, err)
			}
			sameTree(t, before, snapshot(t, home))
			changes, err := InstallHooks(context.Background(), c.host, events, false)
			if err != nil || len(changes) != len(events) {
				t.Fatalf("install = %v, %v", changes, err)
			}
			installed, err := HookStatus(c.host)
			if err != nil || !slices.Equal(installed, events) {
				t.Fatalf("status = %v, %v, want %v", installed, err, events)
			}
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(data), `"/opt/ax bin/ax" hook run`) && !strings.Contains(string(data), `ax bin`) {
				t.Fatalf("hook file = %q, %v", data, err)
			}
			if again, err := InstallHooks(context.Background(), c.host, events, false); err != nil || len(again) != 0 {
				t.Fatalf("repeat install = %v, %v", again, err)
			}
			removed, err := RemoveHooks(context.Background(), c.host, false)
			if err != nil || len(removed) != len(events) {
				t.Fatalf("remove = %v, %v", removed, err)
			}
			sameTree(t, before, snapshot(t, home))
		})
	}
}

func TestHooksRemovalKeepsEditsMadeAfterInstall(t *testing.T) {
	fakeAX(t)
	home := isolateHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, path, messyClaudeSettings)
	if _, err := InstallHooks(context.Background(), "claude", []hook.Event{hook.EventStop, hook.EventSessionStart}, false); err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["theme"] = json.RawMessage(`"dark"`)
	edited, _ := json.Marshal(doc)
	writeTestFile(t, path, string(edited))
	if _, err := RemoveHooks(context.Background(), "claude", false); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	var after struct {
		Model, Theme string
		Hooks        map[string][]struct {
			Hooks []hookEntry `json:"hooks"`
		}
	}
	if err := json.Unmarshal(data, &after); err != nil {
		t.Fatal(err)
	}
	if after.Model != "opus" || after.Theme != "dark" || len(after.Hooks) != 1 || after.Hooks["Stop"][0].Hooks[0].Command != "user-stop.sh" {
		t.Fatalf("after removal = %s", data)
	}
	if left, err := HookStatus("claude"); err != nil || len(left) != 0 {
		t.Fatalf("status after remove = %v, %v", left, err)
	}
}

func TestHooksRefuseUnparsableFilesAndUnsupportedHosts(t *testing.T) {
	fakeAX(t)
	home := isolateHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, path, `{"hooks": `)
	if _, err := InstallHooks(context.Background(), "claude", []hook.Event{hook.EventStop}, false); err == nil {
		t.Fatal("edited a file it cannot parse")
	}
	if data, _ := os.ReadFile(path); string(data) != `{"hooks": ` {
		t.Fatalf("file changed: %q", data)
	}
	unsupported := []string{"agy", "zed", "hermes"}
	for _, name := range unsupported {
		events, note := HookSupport(name)
		if len(events) != 0 || note == "" {
			t.Fatalf("%s support = %v, %q", name, events, note)
		}
		if _, err := InstallHooks(context.Background(), name, []hook.Event{hook.EventStop}, false); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("%s install = %v", name, err)
		}
		if changes, err := RemoveHooks(context.Background(), name, false); err != nil || len(changes) != 0 {
			t.Fatalf("%s remove = %v, %v", name, changes, err)
		}
	}
	if _, err := InstallHooks(context.Background(), "cursor", []hook.Event{hook.EventInputNeeded}, false); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("cursor input-needed = %v", err)
	}
}

func TestUninstallLeavesNoTraceForEveryHarness(t *testing.T) {
	for _, info := range List() {
		t.Run(info.Name, func(t *testing.T) {
			fakeAX(t)
			home := isolateHome(t)
			if info.Name == "claude" {
				writeTestFile(t, filepath.Join(home, ".claude", "settings.json"), messyClaudeSettings)
			}
			before := snapshot(t, home)
			if _, err := Install(info.Name, ""); err != nil {
				t.Fatal(err)
			}
			if events, _ := HookSupport(info.Name); len(events) != 0 {
				if _, err := InstallHooks(context.Background(), info.Name, events, false); err != nil {
					t.Fatal(err)
				}
			}
			// A second install-and-remove cycle shows nothing accumulates.
			if _, err := Remove(info.Name, ""); err != nil {
				t.Fatalf("remove: %v", err)
			}
			sameTree(t, before, snapshot(t, home))
			if _, err := Install(info.Name, ""); err != nil {
				t.Fatalf("reinstall: %v", err)
			}
			if _, err := Remove(info.Name, ""); err != nil {
				t.Fatal(err)
			}
			sameTree(t, before, snapshot(t, home))
		})
	}
}

func TestUninstallRemovesIntegrationsUnderEarlierNativeHome(t *testing.T) {
	home := isolateHome(t)
	before := snapshot(t, home)
	first := filepath.Join(tempDir(t), "codex-a")
	t.Setenv("CODEX_HOME", first)
	if _, err := Install("codex", ""); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", filepath.Join(tempDir(t), "codex-b"))
	if _, err := Remove("codex", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(first, "skills", "ax", "SKILL.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("integration under the earlier location remains: %v", err)
	}
	sameTree(t, before, snapshot(t, home))
}

func TestInstallUpgradesAnUnmodifiedOlderIntegrationInPlace(t *testing.T) {
	isolateHome(t)
	home := tempDir(t)
	current := skill
	t.Cleanup(func() { skill = current })
	skill = current + "\nolder wording\n"
	if _, err := Install("pi", home); err != nil {
		t.Fatal(err)
	}
	skill = current
	paths, err := Install("pi", home)
	if err != nil || len(paths) == 0 {
		t.Fatalf("upgrade = %v, %v", paths, err)
	}
	got, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "skills", "ax", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(got), current) || strings.Contains(string(got), "older wording") {
		t.Fatalf("skill after upgrade = %q, %v", got, err)
	}
	if status, err := Probe("pi"); err != nil || status.SkillIssue != "" {
		t.Fatalf("probe = %+v, %v", status, err)
	}
	writeTestFile(t, filepath.Join(home, ".pi", "agent", "skills", "ax", "SKILL.md"), "mine")
	skill = current + "\nnewer\n"
	if _, err := Install("pi", home); err == nil {
		t.Fatal("upgraded over a user-edited skill")
	}
}

func TestSessionsReportTheirHostAndStopOnProtocolErrors(t *testing.T) {
	installFakeCodex(t, fakeCodexEmptyMCPList+"printf '%s\\n' \"$AX_HOST\" >&2\nprintf '{\"type\":\"x\"}\\nnot json\\n'\nsleep 30")
	var errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	err := Run(ctx, Request{Host: "codex", Prompt: "task"}, nil, &errOut)
	if err == nil || time.Since(start) > 15*time.Second {
		t.Fatalf("run = %v after %v; a protocol error must stop the child", err, time.Since(start))
	}
	if !strings.Contains(errOut.String(), "codex") {
		t.Fatalf("child saw AX_HOST %q", errOut.String())
	}
}

func TestCurrentComesFromAdapterMarkers(t *testing.T) {
	t.Setenv("AX_HOST", "")
	for _, info := range List() {
		for _, key := range info.SessionEnv {
			t.Setenv(key, "")
		}
	}
	if Current() != "" {
		t.Fatal("no marker set but a host was reported")
	}
	t.Setenv("CURSOR_AGENT", "1")
	if got := Current(); got != "cursor" {
		t.Fatalf("current = %q", got)
	}
	t.Setenv("AX_HOST", "hermes")
	if got := Current(); got != "hermes" {
		t.Fatalf("AX_HOST must win, got %q", got)
	}
}

func TestSymlinkedConfigDirectoriesInstallAndRemove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	for _, name := range []string{"claude", "pi", "opencode"} {
		t.Run(name, func(t *testing.T) {
			home := isolateHome(t)
			dotfiles := tempDir(t)
			var link string
			switch name {
			case "claude":
				link = ".claude"
			case "pi":
				link = ".pi"
			default:
				link = ".config"
			}
			path := filepath.Join(home, link)
			// On Linux isolateHome creates ~/.config before this symlink fixture.
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := os.Symlink(dotfiles, path); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, home)
			beforeTarget := snapshot(t, dotfiles)
			paths, err := Install(name, "")
			if err != nil || len(paths) == 0 {
				t.Fatalf("install = %v, %v", paths, err)
			}
			for _, path := range paths {
				if !strings.HasPrefix(path, dotfiles) {
					t.Fatalf("wrote %s outside the link target %s", path, dotfiles)
				}
			}
			if status, err := Probe(name); err != nil || !status.SkillInstalled {
				t.Fatalf("probe = %+v, %v", status, err)
			}
			if _, err := Remove(name, ""); err != nil {
				t.Fatal(err)
			}
			sameTree(t, before, snapshot(t, home))
			sameTree(t, beforeTarget, snapshot(t, dotfiles))
		})
	}
}

func hookTestSetup(t *testing.T, content string) string {
	t.Helper()
	fakeAX(t)
	home := isolateHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	if content != "" {
		writeTestFile(t, path, content)
	}
	return path
}

func TestGetterNeverMovesLegacyState(t *testing.T) {
	home := isolateHome(t)
	legacy := filepath.Join(home, ".local", "state", "ax", "harness-integrations")
	writeTestFile(t, filepath.Join(legacy, "marker"), "keep")
	t.Setenv("AX_STATE_DIR", filepath.Join(tempDir(t), "state"))
	before := snapshot(t, home)
	if _, err := IntegrationStateDir(); err != nil {
		t.Fatal(err)
	}
	if err := migrateLegacyState(); err != nil {
		t.Fatal(err)
	}
	sameTree(t, before, snapshot(t, home))
	// Without AX_STATE_DIR the getter still moves nothing; only install or uninstall migrate.
	t.Setenv("AX_STATE_DIR", "")
	if _, err := IntegrationStateDir(); err != nil {
		t.Fatal(err)
	}
	sameTree(t, before, snapshot(t, home))
	if err := migrateLegacyState(); err != nil {
		t.Fatal(err)
	}
	dir, _ := IntegrationStateDir()
	if data, err := os.ReadFile(filepath.Join(dir, "marker")); err != nil || string(data) != "keep" {
		t.Fatalf("migration did not move legacy state: %q, %v", data, err)
	}
}

func TestHooksSecondInstallKeepsUserEdit(t *testing.T) {
	path := hookTestSetup(t, messyClaudeSettings)
	ctx := context.Background()
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	edited := strings.Replace(string(data), `"opus"`, `"sonnet"`, 1)
	writeTestFile(t, path, edited)
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventStop, hook.EventSessionStart}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveHooks(ctx, "claude", false); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), `"sonnet"`) || strings.Contains(string(data), "hook run") || !strings.Contains(string(data), "user-stop.sh") {
		t.Fatalf("user edit lost or hook left: %s", data)
	}
}

func TestHooksSecondInstallDoesNotDeleteUserAddedContent(t *testing.T) {
	path := hookTestSetup(t, "")
	ctx := context.Background()
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	writeTestFile(t, path, strings.Replace(string(data), "{", `{"theme":"dark",`, 1))
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventSessionStart}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveHooks(ctx, "claude", false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"theme"`) {
		t.Fatalf("file with user content was deleted or changed: %q, %v", data, err)
	}
}

func TestHooksKeepKeyOrderAndDoNotEscape(t *testing.T) {
	path := hookTestSetup(t, "{\n\t\"z\": \"a && b\",\n\t\"a\": 1\n}\n")
	if _, err := InstallHooks(context.Background(), "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	if !strings.Contains(text, "\t\"z\": \"a && b\",\n\t\"a\": 1,\n\t\"hooks\"") || strings.Contains(text, `\u0026`) {
		t.Fatalf("file reformatted: %s", text)
	}
	if _, err := RemoveHooks(context.Background(), "claude", false); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "{\n\t\"z\": \"a && b\",\n\t\"a\": 1\n}\n" {
		t.Fatalf("not restored: %q", data)
	}
}

func TestHooksWriteThroughSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	path := hookTestSetup(t, "")
	target := filepath.Join(tempDir(t), "dotfiles-settings.json")
	writeTestFile(t, target, "{\"model\": \"opus\"}\n")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallHooks(context.Background(), "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v, %v", info, err)
	}
	if data, _ := os.ReadFile(target); !strings.Contains(string(data), "hook run") {
		t.Fatalf("target not written: %s", data)
	}
	if _, err := RemoveHooks(context.Background(), "claude", false); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link lost on uninstall: %v, %v", info, err)
	}
	if data, _ := os.ReadFile(target); string(data) != "{\"model\": \"opus\"}\n" {
		t.Fatalf("target = %q", data)
	}
}

func TestHooksNullDocumentsDoNotPanic(t *testing.T) {
	for _, content := range []string{"null", `{"hooks": null}`, `{"hooks":{"Stop":null}}`} {
		path := hookTestSetup(t, content)
		if _, err := InstallHooks(context.Background(), "claude", []hook.Event{hook.EventStop}, false); err != nil {
			t.Fatalf("%s: %v", content, err)
		}
		if installed, err := HookStatus("claude"); err != nil || len(installed) != 1 {
			t.Fatalf("%s: status %v, %v", content, installed, err)
		}
		if _, err := RemoveHooks(context.Background(), "claude", false); err != nil {
			t.Fatalf("%s: %v", content, err)
		}
		_ = path
	}
}

func TestHooksFailedSecondInstallKeepsFirstReceipt(t *testing.T) {
	path := hookTestSetup(t, "")
	ctx := context.Background()
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions differ on Windows")
	}
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventSessionStart}, false); err == nil {
		t.Skip("directory is writable here (running as root)")
	}
	os.Chmod(dir, 0700)
	if receipt, err := readHookReceipt("claude"); err != nil || receipt == nil || receipt.record(path) == nil {
		t.Fatalf("receipt lost: %v, %v", receipt, err)
	}
}

func TestHooksRemovedFromEveryRecordedDirectory(t *testing.T) {
	fakeAX(t)
	isolateHome(t)
	first, second := tempDir(t), tempDir(t)
	ctx := context.Background()
	t.Setenv("CLAUDE_CONFIG_DIR", first)
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", second)
	if _, err := InstallHooks(ctx, "claude", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", tempDir(t))
	if _, err := RemoveHooks(ctx, "claude", false); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{first, second} {
		if _, err := os.Stat(filepath.Join(dir, "settings.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("hooks left in %s: %v", dir, err)
		}
	}
}

func TestCursorHooksHonourConfigDir(t *testing.T) {
	fakeAX(t)
	isolateHome(t)
	dir := tempDir(t)
	t.Setenv("CURSOR_CONFIG_DIR", dir)
	if _, err := InstallHooks(context.Background(), "cursor", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hooks.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveHooks(context.Background(), "cursor", false); err != nil {
		t.Fatal(err)
	}
}

func TestPiOpenCodeAndVSCodeReportTheirRealEvents(t *testing.T) {
	want := map[string][]hook.Event{
		"pi": {hook.EventSessionStart, hook.EventSessionEnd, hook.EventPrompt, hook.EventStop, hook.EventInputNeeded,
			hook.EventTool, hook.EventCompact},
		"opencode": {hook.EventSessionStart, hook.EventPrompt, hook.EventStop, hook.EventInputNeeded},
		"vscode": {hook.EventSessionStart, hook.EventSessionEnd, hook.EventPrompt, hook.EventStop, hook.EventTool,
			hook.EventSubagentStop, hook.EventCompact},
	}
	for name, events := range want {
		if got, note := HookSupport(name); !slices.Equal(got, events) || !strings.Contains(note, "checked 2026-") {
			t.Errorf("%s support = %v, %q; want %v and a dated source", name, got, note, events)
		}
	}
	fakeAX(t)
	isolateHome(t)
	if _, err := InstallHooks(context.Background(), "opencode", []hook.Event{hook.EventSessionEnd}, false); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("opencode session-end = %v", err)
	}
	// Each event is switched on by itself and only its own entry is written.
	if _, err := InstallHooks(context.Background(), "pi", []hook.Event{hook.EventStop}, false); err != nil {
		t.Fatal(err)
	}
	if got, err := HookStatus("pi"); err != nil || !slices.Equal(got, []hook.Event{hook.EventStop}) {
		t.Fatalf("pi status = %v, %v", got, err)
	}
	dir, _ := piAgentDir()
	data, _ := os.ReadFile(filepath.Join(dir, "ax-hooks.json"))
	if !strings.Contains(string(data), `"agent_settled"`) || strings.Contains(string(data), `"input"`) || !strings.Contains(string(data), "--host pi") {
		t.Fatalf("pi hook file = %s", data)
	}
	if _, err := RemoveHooks(context.Background(), "pi", false); err != nil {
		t.Fatal(err)
	}
}

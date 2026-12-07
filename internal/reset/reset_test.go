package reset

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/host"
)

func testEnv(t *testing.T, goos OS) Env {
	home := t.TempDir()
	return Env{Home: home, GOOS: goos, Getenv: func(string) string { return "" }}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// snapshot maps every path under root to a digest, so two trees compare byte for byte.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			to, _ := os.Readlink(p)
			out[rel] = "link:" + to
		case d.IsDir():
			out[rel] = "dir"
		default:
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			out[rel] = string(sum[:])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func claudeHome(t *testing.T) Env {
	env := testEnv(t, OSLinux)
	c := filepath.Join(env.Home, ".claude")
	write(t, filepath.Join(c, "CLAUDE.md"), "my memory")
	write(t, filepath.Join(c, "settings.json"), `{"model":"x"}`)
	write(t, filepath.Join(c, ".credentials.json"), "secret")
	write(t, filepath.Join(c, "history.jsonl"), "prompt\n")
	write(t, filepath.Join(c, "projects", "-a", "memory", "MEMORY.md"), "notes")
	write(t, filepath.Join(c, "projects", "-a", "s1.jsonl"), "transcript")
	write(t, filepath.Join(c, "projects", "-a", "s1", "subagents", "x.jsonl"), "sub")
	write(t, filepath.Join(c, "plugins", "installed_plugins.json"), "{}")
	write(t, filepath.Join(c, "skills", "ax", "SKILL.md"), "ax skill")
	write(t, filepath.Join(c, "skills", "mine", "SKILL.md"), "mine")
	write(t, filepath.Join(c, "agents", "ax-reviewer.md"), "ax agent")
	write(t, filepath.Join(c, "cache", "changelog.md"), "cache")
	write(t, filepath.Join(c, "sessions", "1.json"), "live")
	write(t, filepath.Join(env.Home, ".claude.json"), `{"account":1}`)
	return env
}

func paths(items []Item) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.Path)
	}
	slices.Sort(out)
	return out
}

func TestPreviewSelectsByCategoryAndKeepsRequired(t *testing.T) {
	env := claudeHome(t)
	c := filepath.Join(env.Home, ".claude")
	plan, err := Preview(env, []string{"claude"}, Categories(), IncludeSensitive())
	if err != nil {
		t.Fatal(err)
	}
	got := paths(plan.Clear)
	for _, want := range []string{
		filepath.Join(c, "CLAUDE.md"), filepath.Join(c, "settings.json"), filepath.Join(c, "history.jsonl"),
		filepath.Join(c, "projects", "-a", "memory"), filepath.Join(c, "projects", "-a", "s1.jsonl"), filepath.Join(c, "projects", "-a", "s1"),
		filepath.Join(c, "plugins", "installed_plugins.json"), filepath.Join(c, "skills", "mine"), filepath.Join(c, "cache", "changelog.md"),
	} {
		if !slices.Contains(got, want) {
			t.Errorf("preview lacks %s\n got %v", want, got)
		}
	}
	for _, never := range []string{
		filepath.Join(c, ".credentials.json"), filepath.Join(env.Home, ".claude.json"), filepath.Join(c, "sessions"),
		filepath.Join(c, "skills", "ax"), filepath.Join(c, "agents", "ax-reviewer.md"),
	} {
		if slices.Contains(got, never) {
			t.Errorf("preview selects %s, which must be kept", never)
		}
	}
	kept := paths(plan.Kept)
	if !slices.Contains(kept, filepath.Join(c, ".credentials.json")) || !slices.Contains(kept, filepath.Join(env.Home, ".claude.json")) {
		t.Errorf("kept list = %v", kept)
	}
	for _, item := range plan.Clear {
		if item.Size == 0 && item.Files > 0 {
			t.Errorf("%s has files but no size", item.Path)
		}
	}

	only, _ := Preview(env, []string{"claude"}, []Category{CategoryMemory})
	for _, item := range only.Clear {
		if item.Category != CategoryMemory {
			t.Errorf("--what memory selected %s (%s)", item.Path, item.Category)
		}
	}
	if len(only.Clear) != 2 {
		t.Errorf("memory paths = %v", paths(only.Clear))
	}
}

func TestApplyBackupAndUndoRestoreByteIdentical(t *testing.T) {
	env := claudeHome(t)
	before := snapshot(t, env.Home)
	plan, _ := Preview(env, []string{"claude"}, Categories(), IncludeSensitive())
	m := &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Keep: 3, Now: func() time.Time { return time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC) }}
	b, err := m.Apply(t.Context(), plan, true)
	if err != nil {
		t.Fatal(err)
	}
	c := filepath.Join(env.Home, ".claude")
	for _, gone := range []string{"CLAUDE.md", "settings.json", "history.jsonl", filepath.Join("projects", "-a", "memory"), filepath.Join("skills", "mine")} {
		if _, err := os.Lstat(filepath.Join(c, gone)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still there after apply", gone)
		}
	}
	for _, stays := range []string{".credentials.json", filepath.Join("skills", "ax", "SKILL.md"), filepath.Join("agents", "ax-reviewer.md"), filepath.Join("sessions", "1.json"), "skills", "plugins"} {
		if _, err := os.Lstat(filepath.Join(c, stays)); err != nil {
			t.Errorf("%s must survive: %v", stays, err)
		}
	}
	if _, err := os.Stat(filepath.Join(env.Home, ".claude.json")); err != nil {
		t.Error("~/.claude.json must survive")
	}
	list, _ := m.List()
	if len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("backups = %+v", list)
	}
	if _, err := m.Undo(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, env.Home)
	if len(after) != len(before) {
		t.Errorf("tree size %d, want %d", len(after), len(before))
	}
	for p, sum := range before {
		if after[p] != sum {
			t.Errorf("%s differs after undo", p)
		}
	}
	if list, _ = m.List(); len(list) != 0 {
		t.Errorf("backup not consumed: %+v", list)
	}
}

func TestApplyWithoutBackupDeletes(t *testing.T) {
	env := claudeHome(t)
	plan, _ := Preview(env, []string{"claude"}, []Category{CategoryHistory})
	m := &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Now: time.Now}
	if _, err := m.Apply(t.Context(), plan, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(env.Home, ".claude", "history.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Error("history.jsonl survived")
	}
	if list, _ := m.List(); len(list) != 0 {
		t.Error("a backup was made with backup off")
	}
}

func TestBackupsPrunedToKeep(t *testing.T) {
	env := testEnv(t, OSLinux)
	m := &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Keep: 2}
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	for i := range 4 {
		write(t, filepath.Join(env.Home, ".claude", "history.jsonl"), string(rune('a'+i)))
		plan, _ := Preview(env, []string{"claude"}, []Category{CategoryHistory})
		if _, err := m.Apply(t.Context(), plan, true); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := m.List()
	if len(list) != 2 || list[0].ID < list[1].ID {
		t.Errorf("kept %+v, want the two newest, newest first", list)
	}
}

func TestFailedApplyRollsBack(t *testing.T) {
	env := claudeHome(t)
	before := snapshot(t, env.Home)
	plan, _ := Preview(env, []string{"claude"}, Categories(), IncludeSensitive())
	plan.Clear = append(plan.Clear, Item{Path: filepath.Join(env.Home, ".claude", "nope", "missing")})
	m := &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Now: time.Now}
	if _, err := m.Apply(t.Context(), plan, true); err == nil {
		t.Fatal("expected failure for a path that vanished")
	}
	after := snapshot(t, env.Home)
	if len(after) != len(before) {
		t.Errorf("rollback left %d entries, want %d", len(after), len(before))
	}
	if list, _ := m.List(); len(list) != 0 {
		t.Errorf("failed apply left backup %+v", list)
	}
}

func TestSymlinkedConfigDirIsNotFollowedOnClear(t *testing.T) {
	env := testEnv(t, OSLinux)
	target := filepath.Join(t.TempDir(), "outside.txt")
	write(t, target, "keep me")
	write(t, filepath.Join(env.Home, ".claude", "settings.json"), "{}")
	if err := os.Symlink(target, filepath.Join(env.Home, ".claude", "history.jsonl")); err != nil {
		t.Skip("symlinks unavailable")
	}
	plan, _ := Preview(env, []string{"claude"}, []Category{CategoryHistory})
	m := &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Now: time.Now}
	if _, err := m.Apply(t.Context(), plan, false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep me" {
		t.Errorf("the link target changed: %q %v", data, err)
	}
}

func TestEveryHostHasATableAndRowsStayInsideRoots(t *testing.T) {
	for _, info := range host.List() {
		if _, err := Lookup(info.Name); err != nil {
			t.Errorf("host %s has no reset table: %v", info.Name, err)
		}
	}
	for _, name := range []string{"claude", "codex", "pi", "opencode", "cursor", "zed", "vscode", "hermes", "agy"} {
		if _, err := Lookup(name); err != nil {
			t.Errorf("R1 harness %s missing: %v", name, err)
		}
	}
	for _, goos := range []OS{OSDarwin, OSLinux, OSWindows} {
		env := testEnv(t, OS(goos))
		for _, h := range Harnesses() {
			if h.Unverified != "" {
				if len(h.Entries) != 0 {
					t.Errorf("%s offers paths yet is unverified", h.Name)
				}
				continue
			}
			roots := h.Roots(env)
			for _, e := range h.Entries {
				if roots[e.Root] == "" {
					t.Errorf("%s/%s: unknown root %q", goos, h.Name, e.Root)
				}
				if e.Source == "" || e.Role == "" || e.Category == "" {
					t.Errorf("%s: row %q lacks source, role or category", h.Name, e.Path)
				}
				if e.Role != RoleDisposable && e.Note == "" {
					t.Errorf("%s: kept row %q needs a note saying why", h.Name, e.Path)
				}
				if strings.Contains(e.Path, "..") {
					t.Errorf("%s: row %q escapes its root", h.Name, e.Path)
				}
			}
		}
	}
}

func TestEnvironmentDirectoriesOverrideDefaults(t *testing.T) {
	env := testEnv(t, OSLinux)
	custom := t.TempDir()
	env.Getenv = func(k string) string {
		if k == "CODEX_HOME" {
			return custom
		}
		return ""
	}
	write(t, filepath.Join(custom, "history.jsonl"), "x")
	plan, _ := Preview(env, []string{"codex"}, []Category{CategoryHistory})
	if got := paths(plan.Clear); len(got) != 1 || got[0] != filepath.Join(custom, "history.jsonl") {
		t.Errorf("CODEX_HOME ignored: %v", got)
	}
}

func TestZedUsesPerOSLocations(t *testing.T) {
	for goos, want := range map[OS]string{OSDarwin: "Library/Application Support/Zed", OSLinux: ".local/share/zed"} {
		env := testEnv(t, OS(goos))
		z, _ := Lookup("zed")
		if got := z.Roots(env)["data"]; !strings.HasSuffix(filepath.ToSlash(got), want) {
			t.Errorf("%s data root = %s, want suffix %s", goos, got, want)
		}
	}
}

func TestHermesOffersOnlyWhatItsDocsNameAndKeepsCredentials(t *testing.T) {
	env := testEnv(t, OSLinux)
	home := filepath.Join(env.Home, ".hermes")
	write(t, filepath.Join(home, "logs", "gateway.log"), "log")
	write(t, filepath.Join(home, ".env"), "KEY=1")
	write(t, filepath.Join(home, "auth.json"), "{}")
	write(t, filepath.Join(home, "state.db"), "db")
	plan, err := Preview(env, []string{"hermes"}, Categories(), IncludeSensitive())
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(plan.Clear); !slices.Equal(got, []string{filepath.Join(home, "logs", "gateway.log")}) {
		t.Errorf("clear = %v", got)
	}
	for _, name := range []string{".env", "auth.json", "state.db"} {
		if !slices.Contains(paths(plan.Kept), filepath.Join(home, name)) {
			t.Errorf("%s not kept", name)
		}
	}
}

func TestUnknownHarnessAndCategoryErrorsListValidValues(t *testing.T) {
	if _, err := Preview(testEnv(t, OSLinux), []string{"emacs"}, nil); err == nil || !strings.Contains(err.Error(), "claude") {
		t.Errorf("error = %v", err)
	}
	if _, err := ParseCategories("memory,junk"); err == nil || !strings.Contains(err.Error(), "history") {
		t.Errorf("error = %v", err)
	}
	if got, _ := ParseCategories(""); len(got) != 5 {
		t.Errorf("default categories = %v", got)
	}
}

func TestRunningUsesPlatformCommand(t *testing.T) {
	var asked [][]string
	run := func(_ context.Context, argv []string) ([]byte, error) {
		asked = append(asked, argv)
		if argv[0] == "tasklist" {
			return []byte(`"claude.exe","12","Console"`), nil
		}
		if argv[len(argv)-1] == "codex" {
			return []byte("123\n"), nil
		}
		return nil, &exec.ExitError{}
	}
	if got := Running(t.Context(), OSWindows, run, []string{"claude", "pi"}); !slices.Equal(got, []string{"claude"}) {
		t.Errorf("windows running = %v", got)
	}
	if got := Running(t.Context(), OSLinux, run, []string{"codex", "pi"}); !slices.Equal(got, []string{"codex"}) {
		t.Errorf("unix running = %v", got)
	}
	if asked[len(asked)-1][0] != "pgrep" {
		t.Errorf("unix probe = %v", asked[len(asked)-1])
	}
}

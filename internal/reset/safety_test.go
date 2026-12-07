package reset

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func newManager(t *testing.T) *Manager {
	return &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Keep: 10, Now: time.Now}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSymlinkedCategoryDirectoryIsClearedAsLinkNeverTraversed(t *testing.T) {
	for _, backup := range []bool{false, true} {
		env := testEnv(t, OSLinux)
		outside := t.TempDir()
		write(t, filepath.Join(outside, "other-tool", "SKILL.md"), "belongs to another tool")
		c := filepath.Join(env.Home, ".claude")
		write(t, filepath.Join(c, "CLAUDE.md"), "m")
		if err := os.Symlink(outside, filepath.Join(c, "skills")); err != nil {
			t.Skip("symlinks unavailable")
		}
		plan, err := Preview(env, []string{"claude"}, []Category{CategoryPlugins})
		if err != nil {
			t.Fatal(err)
		}
		if got := paths(plan.Clear); !slices.Equal(got, []string{filepath.Join(c, "skills")}) {
			t.Fatalf("plan = %v, want only the link itself", got)
		}
		m := newManager(t)
		if _, err := m.Apply(t.Context(), plan, backup); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(outside, "other-tool", "SKILL.md")); got != "belongs to another tool" {
			t.Errorf("backup=%v: link target changed: %q", backup, got)
		}
		if _, err := os.Lstat(filepath.Join(c, "skills")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("backup=%v: the link itself was not cleared", backup)
		}
		if backup {
			if _, err := m.Undo(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			if to, err := os.Readlink(filepath.Join(c, "skills")); err != nil || to != outside {
				t.Errorf("undo restored %q, %v; want the link back", to, err)
			}
		}
	}
}

func TestLinkInTheMiddleOfAPathLeadingOutIsKeptNotCleared(t *testing.T) {
	env := testEnv(t, OSLinux)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "proj", "memory", "MEMORY.md"), "not ours")
	c := filepath.Join(env.Home, ".claude")
	write(t, filepath.Join(c, "CLAUDE.md"), "m")
	if err := os.Symlink(outside, filepath.Join(c, "projects")); err != nil {
		t.Skip("symlinks unavailable")
	}
	plan, err := Preview(env, []string{"claude"}, []Category{CategoryMemory, CategoryHistory})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths(plan.Clear) {
		if strings.HasPrefix(p, filepath.Join(c, "projects")) {
			t.Errorf("plan clears %s through a link that leaves the harness directory", p)
		}
	}
	if !slices.Contains(paths(plan.Kept), filepath.Join(c, "projects", "proj", "memory")) {
		t.Errorf("kept = %v, want the escaping path listed as kept", paths(plan.Kept))
	}
}

func TestTwoAppliesInOneInstantKeepSeparateBackups(t *testing.T) {
	env := testEnv(t, OSLinux)
	m := newManager(t)
	fixed := time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC)
	m.Now = func() time.Time { return fixed }
	h := filepath.Join(env.Home, ".claude", "history.jsonl")
	var ids []string
	for _, text := range []string{"first", "second"} {
		write(t, h, text)
		plan, _ := Preview(env, []string{"claude"}, []Category{CategoryHistory})
		b, err := m.Apply(t.Context(), plan, true)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	if ids[0] == ids[1] {
		t.Fatalf("both applies got backup ID %s", ids[0])
	}
	if list, _ := m.List(); len(list) != 2 {
		t.Fatalf("backups = %+v, want both", list)
	}
	if _, err := m.Undo(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, h); got != "first" {
		t.Errorf("undo of the first backup gave %q", got)
	}
}

func TestUndoRetryKeepsItemsAlreadyRestored(t *testing.T) {
	root := t.TempDir()
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "blocked", "b"), filepath.Join(root, "c")
	write(t, a, "A")
	write(t, b, "B")
	write(t, c, "C")
	m := newManager(t)
	plan := Plan{Clear: []Item{{Path: a}, {Path: b}, {Path: c}}}
	if _, err := m.Apply(t.Context(), plan, true); err != nil {
		t.Fatal(err)
	}
	// Item b cannot be restored while a file sits where its directory goes.
	if err := os.RemoveAll(filepath.Join(root, "blocked")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "blocked"), "in the way")
	if _, err := m.Undo(t.Context(), ""); err == nil {
		t.Fatal("expected the undo to fail at the blocked item")
	}
	if got := readFile(t, a); got != "A" {
		t.Fatalf("a = %q after the failed undo", got)
	}
	if err := os.Remove(filepath.Join(root, "blocked")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Undo(t.Context(), ""); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for path, want := range map[string]string{a: "A", b: "B", c: "C"} {
		if got := readFile(t, path); got != want {
			t.Errorf("%s = %q after the retry, want %q", path, got, want)
		}
	}
	if list, _ := m.List(); len(list) != 0 {
		t.Errorf("backup not consumed: %+v", list)
	}
}

func TestFailedApplyWithFailedRollbackKeepsTheBackup(t *testing.T) {
	root := t.TempDir()
	x, dir := filepath.Join(root, "dir", "x"), filepath.Join(root, "dir")
	write(t, x, "X")
	write(t, filepath.Join(dir, "y"), "Y")
	m := newManager(t)
	// x moves out, then dir (without x) moves out, then a missing path fails.
	// Rolling back puts x back first, which recreates dir, so dir cannot go back.
	plan := Plan{Clear: []Item{{Path: x}, {Path: dir}, {Path: filepath.Join(root, "missing", "z")}}}
	_, err := m.Apply(t.Context(), plan, true)
	if err == nil {
		t.Fatal("expected failure")
	}
	list, lerr := m.List()
	if lerr != nil || len(list) != 1 {
		t.Fatalf("backups = %+v, %v; the one holding dir must stay (error: %v)", list, lerr, err)
	}
	if !strings.Contains(err.Error(), list[0].ID) {
		t.Errorf("error does not name the backup: %v", err)
	}
	if got := readFile(t, filepath.Join(m.backupDir(list[0].ID), list[0].Items[0].Stored, "y")); got != "Y" {
		t.Errorf("stored copy = %q", got)
	}
}

func TestSettingsFilesThatMayHoldCredentialsAreKeptByDefault(t *testing.T) {
	env := claudeHome(t)
	c := filepath.Join(env.Home, ".claude")
	settings := filepath.Join(c, "settings.json")
	plan, _ := Preview(env, []string{"claude"}, Categories())
	if slices.Contains(paths(plan.Clear), settings) {
		t.Error("settings.json cleared by default")
	}
	var note string
	for _, item := range plan.Kept {
		if item.Path == settings {
			note = item.Note
		}
	}
	if !strings.Contains(note, "credentials") || !strings.Contains(note, "--what settings") {
		t.Errorf("preview note = %q", note)
	}
	plan, _ = Preview(env, []string{"claude"}, []Category{CategorySettings}, IncludeSensitive())
	if !slices.Contains(paths(plan.Clear), settings) {
		t.Error("naming the settings category must select settings.json")
	}
	codex := testEnv(t, OSLinux)
	write(t, filepath.Join(codex.Home, ".codex", "config.toml"), "token = 'x'")
	plan, _ = Preview(codex, []string{"codex"}, Categories())
	if len(plan.Clear) != 0 || len(plan.Kept) == 0 {
		t.Errorf("codex config.toml: clear %v kept %v", paths(plan.Clear), paths(plan.Kept))
	}
}

func TestRunningMatchesNamesIgnoringCaseAndCommandLines(t *testing.T) {
	var asked [][]string
	run := func(_ context.Context, argv []string) ([]byte, error) {
		asked = append(asked, argv)
		if slices.Contains(argv, "-xi") && argv[len(argv)-1] == "cursor" {
			return []byte("77\n"), nil // pgrep -i finds the process named Cursor
		}
		if slices.Contains(argv, "-fi") && argv[len(argv)-1] == "@anthropic-ai/claude-code" {
			return []byte("88\n"), nil // a Node script has no claude process name
		}
		return nil, &exec.ExitError{}
	}
	got := Running(t.Context(), OSDarwin, run, []string{"cursor", "claude", "pi"})
	if !slices.Equal(got, []string{"cursor", "claude"}) {
		t.Errorf("running = %v", got)
	}
	for _, argv := range asked {
		if argv[0] == "pgrep" && !slices.Contains(argv, "-xi") && !slices.Contains(argv, "-fi") {
			t.Errorf("probe %v is case sensitive", argv)
		}
	}
}

func TestBackupItemsRecordTheirHarness(t *testing.T) {
	env := claudeHome(t)
	plan, _ := Preview(env, []string{"claude"}, []Category{CategoryHistory})
	m := newManager(t)
	b, err := m.Apply(t.Context(), plan, true)
	if err != nil || len(b.Items) == 0 || b.Items[0].Harness != "claude" {
		t.Errorf("items = %+v, %v", b.Items, err)
	}
}

// Undo with nothing to restore says so; it used to report a backup with an
// empty name as missing.
func TestUndoWithoutABackupSaysThereIsNone(t *testing.T) {
	m := &Manager{Dir: filepath.Join(t.TempDir(), "reset"), Keep: 3, Now: time.Now}
	_, err := m.Undo(t.Context(), "")
	if err == nil || err.Error() != "cannot undo a reset: there is no reset backup to restore" {
		t.Errorf("undo with no backup: %v", err)
	}
	_, err = m.Undo(t.Context(), "20260101T000000Z")
	if err == nil || !strings.Contains(err.Error(), `cannot find the reset backup "20260101T000000Z"`) {
		t.Errorf("undo of an unknown backup: %v", err)
	}
}

func TestUndoAndPruneKeepUnlistedStoredFile(t *testing.T) {
	for _, action := range []string{"undo", "prune"} {
		t.Run(action, func(t *testing.T) {
			m := newManager(t)
			m.Keep = 1
			original := filepath.Join(t.TempDir(), "listed")
			write(t, original, "listed data")
			b, err := m.Apply(t.Context(), Plan{Clear: []Item{{Path: original}}}, true)
			if err != nil {
				t.Fatal(err)
			}
			orphan := filepath.Join(m.backupDir(b.ID), "files", "1")
			write(t, orphan, "only surviving copy")
			if action == "undo" {
				_, err = m.Undo(t.Context(), b.ID)
			} else {
				m.Keep = 2
				newer := filepath.Join(t.TempDir(), "newer")
				write(t, newer, "newer backup")
				valid, makeErr := m.Apply(t.Context(), Plan{Clear: []Item{{Path: newer}}}, true)
				if makeErr != nil {
					t.Fatal(makeErr)
				}
				m.Keep = 1
				second := filepath.Join(t.TempDir(), "another")
				const content = "current data\x00\xff\n"
				write(t, second, content)
				plan := Plan{Clear: []Item{{Path: second}}}
				for range 2 {
					_, err = m.Apply(t.Context(), plan, true)
					if err == nil || !strings.Contains(err.Error(), orphan) {
						t.Fatalf("expected retained orphan error: %v", err)
					}
					if readFile(t, second) != content || readFile(t, orphan) != "only surviving copy" || readFile(t, filepath.Join(m.backupDir(b.ID), "files", "0")) != "listed data" {
						t.Fatal("a failed reset changed user data")
					}
				}
				if empty, emptyErr := m.Apply(t.Context(), Plan{}, true); emptyErr != nil || empty.ID != "" {
					t.Fatalf("empty reset created a backup: %+v %v", empty, emptyErr)
				}
				if backups, listErr := m.List(); listErr != nil || len(backups) != 2 || backups[0].ID != valid.ID || backups[1].ID != b.ID || readFile(t, filepath.Join(m.backupDir(valid.ID), "files", "0")) != "newer backup" {
					t.Fatalf("backup set changed: %+v %v", backups, listErr)
				}
			}
			if err == nil || !strings.Contains(err.Error(), orphan) || readFile(t, orphan) != "only surviving copy" {
				t.Fatalf("%s did not preserve and identify unlisted item: %v", action, err)
			}
			if action == "undo" && readFile(t, original) != "listed data" {
				t.Fatal("listed item was not restored")
			}
		})
	}
}

func TestCrossFilesystemUndoRetryAfterPartialSourceCleanup(t *testing.T) {
	m := newManager(t)
	root := t.TempDir()
	original := filepath.Join(root, "project")
	for _, name := range []string{"a", "b"} {
		write(t, filepath.Join(original, name), name+" contents")
	}
	b, err := m.Apply(t.Context(), Plan{Clear: []Item{{Path: original}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	stored := filepath.Join(m.backupDir(b.ID), b.Items[0].Stored)
	retired := filepath.Join(m.backupDir(b.ID), ".restore-cleanup", "0")
	interrupted := errors.New("interrupted cleanup")
	err = copyMove(stored, original, retired, func(path string) error {
		if err := os.Remove(filepath.Join(path, "a")); err != nil {
			return err
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	if _, err := m.Undo(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if readFile(t, filepath.Join(original, name)) != name+" contents" {
			t.Fatalf("retry lost %s", name)
		}
	}
}

func TestUninstallRetiresLockBeforeReleasingWaiters(t *testing.T) {
	m := newManager(t)
	if err := os.Mkdir(m.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, retire := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := m.settle(ctx, false, func(path string) error {
			close(entered)
			select {
			case <-retire:
			case <-ctx.Done():
				return ctx.Err()
			}
			return os.Remove(path)
		})
		done <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second, release := make(chan struct{}), make(chan struct{})
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- m.locked(ctx, func() error {
			close(second)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-second:
		t.Fatal("second operation acquired the lock before retirement")
	case <-time.After(50 * time.Millisecond):
	}
	close(retire)
	select {
	case <-second:
	case err := <-secondDone:
		t.Fatalf("second operation: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	thirdDone := make(chan error, 1)
	go func() { thirdDone <- m.locked(ctx, func() error { return nil }) }()
	select {
	case err := <-thirdDone:
		t.Fatalf("third operation bypassed the second: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	for _, result := range []chan error{done, secondDone, thirdDone} {
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

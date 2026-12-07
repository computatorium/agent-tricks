package uninstall

import (
	"agenttricks/internal/reset"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/dirs"
)

func plant(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func roots(t *testing.T) (state, cache, config string) {
	t.Helper()
	state, cache, config = t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv(dirs.StateVariable, state)
	t.Setenv(dirs.CacheVariable, cache)
	t.Setenv(dirs.ConfigVariable, config)
	return state, cache, config
}

// A keep-awake off that fails may leave an elevated step to undo; the record
// of it, which names the command, must survive the uninstall.
func TestFailedAwakeOffKeepsItsRecord(t *testing.T) {
	state, _, _ := roots(t)
	record := plant(t, filepath.Join(state, dirs.Awake, "awake.json"))
	hook := plant(t, filepath.Join(state, dirs.Hook, "session"))
	failure := errors.New("run sudo pmset -a disablesleep 0")
	err := State(context.Background(), Options{AwakeOff: func(context.Context) error { return failure }})
	if !errors.Is(err, failure) {
		t.Fatalf("State = %v, want the keep-awake failure", err)
	}
	if !exists(record) {
		t.Error("the keep-awake record was deleted although off failed")
	}
	if exists(hook) {
		t.Error("the rest of the state was not removed")
	}
	if err := State(context.Background(), Options{AwakeOff: func(context.Context) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if exists(record) {
		t.Error("the keep-awake record survives a successful off")
	}
}

// Everything ax keeps is removed, files that are not ax's stay, and the
// options keep what they say.
func TestStateRemovesWhatAxMadeAndNothingElse(t *testing.T) {
	state, cache, config := roots(t)
	off := func(context.Context) error { return nil }
	project := strings.Repeat("ab", dirs.ProjectNameLength/2)
	made := []string{
		plant(t, filepath.Join(state, project, "state.json")),
		plant(t, filepath.Join(cache, dirs.Research, "index.json")),
		plant(t, filepath.Join(cache, dirs.Evidence, "prices.json")),
		plant(t, filepath.Join(cache, "0123abcd.json")),
		plant(t, filepath.Join(cache, "0123abcd.json.lock")),
	}
	settings := plant(t, filepath.Join(config, dirs.SettingsFile))
	foreign := plant(t, filepath.Join(cache, "notes.txt"))
	backup := filepath.Join(state, dirs.Reset, "20260101T000000Z", "manifest.json")
	if err := os.MkdirAll(filepath.Dir(backup), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte(`{"id":"20260101T000000Z","items":[{"original":"/a","stored":"files/0"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var lines []string
	report := func(line string) { lines = append(lines, line) }
	if err := State(context.Background(), Options{KeepConfig: true, AwakeOff: off, Report: report, DeleteCommand: "ax uninstall --delete-backups"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range made {
		if exists(path) {
			t.Errorf("%s survives", path)
		}
	}
	if !exists(settings) || !exists(foreign) || !exists(backup) {
		t.Errorf("kept: settings %t, a file that is not ax's %t, the backup %t; want all three", exists(settings), exists(foreign), exists(backup))
	}
	if len(lines) == 0 || !strings.Contains(lines[0], "ax uninstall --delete-backups") {
		t.Errorf("no note about the kept backup: %q", lines)
	}
	if err := State(context.Background(), Options{DeleteBackups: true, AwakeOff: off}); err != nil {
		t.Fatal(err)
	}
	if exists(settings) || exists(backup) || !exists(foreign) {
		t.Errorf("after a full removal: settings %t, backup %t, the foreign file %t", exists(settings), exists(backup), exists(foreign))
	}
}

func TestInterruptedResetSurvivesUninstallAndUndo(t *testing.T) {
	for _, moved := range []int{0, 1, 2} {
		state, _, _ := roots(t)
		manager := reset.DefaultManager(5)
		base := filepath.Join(state, dirs.Reset, "test")
		files := filepath.Join(base, "files")
		if err := os.MkdirAll(files, 0700); err != nil {
			t.Fatal(err)
		}
		b := reset.Backup{ID: "test"}
		for i, name := range []string{"first", "second"} {
			original := plant(t, filepath.Join(t.TempDir(), name))
			stored := filepath.Join("files", name)
			if i < moved {
				if err := os.Rename(original, filepath.Join(base, stored)); err != nil {
					t.Fatal(err)
				}
			}
			b.Items = append(b.Items, reset.BackupItem{Original: original, Stored: stored})
		}
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "manifest.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := State(t.Context(), Options{AwakeOff: func(context.Context) error { return nil }}); err != nil {
			t.Fatal(err)
		}
		backups, err := manager.List()
		if err != nil || len(backups) != 1 {
			t.Fatalf("moved=%d: backups %v, %v", moved, backups, err)
		}
		if _, err := manager.Undo(t.Context(), "test"); err != nil {
			t.Fatal(err)
		}
		for _, item := range b.Items {
			if data, err := os.ReadFile(item.Original); err != nil || string(data) != "x" {
				t.Fatalf("lost %s after %d moves: %v", item.Original, moved, err)
			}
		}
	}
}

func TestManifestlessResetRetainedUnlessDeletionRequested(t *testing.T) {
	state, _, _ := roots(t)
	orphan := plant(t, filepath.Join(state, dirs.Reset, "old", "files", "0"))
	o := Options{AwakeOff: func(context.Context) error { return nil }}
	if err := State(t.Context(), o); err == nil || !exists(orphan) {
		t.Fatalf("uninstall failed to report and retain the only copy: %v", err)
	}
	o.DeleteBackups = true
	if err := State(t.Context(), o); err != nil || exists(orphan) {
		t.Fatalf("explicit deletion: %v", err)
	}
}

// The three root directories behave alike: one the user named through an AX_*
// variable is emptied and left in place; one ax chose is removed when empty.
func TestRootDirectoriesAreTreatedAlike(t *testing.T) {
	variables := map[string]func() (string, error){
		dirs.StateVariable:  dirs.State,
		dirs.CacheVariable:  dirs.Cache,
		dirs.ConfigVariable: dirs.Config,
	}
	for _, named := range []bool{true, false} {
		t.Run(map[bool]string{true: "named", false: "default"}[named], func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
			t.Setenv("APPDATA", filepath.Join(home, "appdata"))
			t.Setenv("LOCALAPPDATA", filepath.Join(home, "localappdata"))
			for variable := range variables {
				value := ""
				if named {
					value = filepath.Join(home, "named-"+strings.ToLower(variable))
				}
				t.Setenv(variable, value)
			}
			roots := map[string]string{}
			for variable, find := range variables {
				dir, err := find()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				roots[variable] = dir
			}
			plant(t, filepath.Join(roots[dirs.ConfigVariable], dirs.SettingsFile))
			plant(t, filepath.Join(roots[dirs.CacheVariable], dirs.Research, "index.json"))
			plant(t, filepath.Join(roots[dirs.StateVariable], dirs.Hook, "session"))
			if err := State(context.Background(), Options{AwakeOff: func(context.Context) error { return nil }}); err != nil {
				t.Fatal(err)
			}
			for variable, dir := range roots {
				if exists(dir) != named {
					t.Errorf("%s (%s): exists %t after uninstall, want %t", variable, dir, exists(dir), named)
				}
			}
		})
	}
}

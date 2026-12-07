package login

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// shimBed is a bed with an ax program for the launchers to link to.
func shimBed(t *testing.T, goos string) (*bed, string) {
	t.Helper()
	b := newBed(t, goos)
	return b, b.program(b.path("ax-dir"), "ax")
}

func (b *bed) shimNames() []string {
	b.t.Helper()
	entries, err := os.ReadDir(b.m.shimDir)
	if err != nil {
		b.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (b *bed) syncShims(exe string) ShimSync {
	b.t.Helper()
	done, err := b.m.SyncShims(exe)
	if err != nil {
		b.t.Fatal(err)
	}
	return done
}

func TestSyncShimsMakesOneLauncherPerHarnessAndAccount(t *testing.T) {
	b, exe := shimBed(t, "linux")
	b.add("claude", "Work")
	b.add("codex", "alt")
	b.add("agy", "other") // Antigravity has no variable, so no launcher can pick its account

	done := b.syncShims(exe)
	want := []string{"claude", "claude-work", "codex", "codex-alt", "pi"}
	if got := b.shimNames(); !slices.Equal(got, want) {
		t.Fatalf("launchers = %q, want %q", got, want)
	}
	if !slices.Equal(done.Created, want) || len(done.Refreshed)+len(done.Removed)+len(done.Warnings) != 0 {
		t.Errorf("sync = %+v", done)
	}
	receipt, err := b.m.loadShimReceipt()
	if err != nil || !slices.Equal(receipt.Names, want) || receipt.Dir != b.m.shimDir || receipt.Target != exe {
		t.Errorf("receipt = %+v, %v; want every launcher recorded", receipt, err)
	}
	if info, err := os.Stat(b.m.shimDir); err != nil || info.Mode().Perm()&0o077 != 0 && b.m.machine.GOOS != "windows" {
		t.Errorf("launcher directory = %v, %v; want it private", info, err)
	}
	if again := b.syncShims(exe); len(again.Created)+len(again.Refreshed)+len(again.Removed)+len(again.Warnings) != 0 {
		t.Errorf("a second sync changed %+v", again)
	}
}

func TestSyncShimsNamesCarryExeOnWindows(t *testing.T) {
	b, exe := shimBed(t, "windows")
	b.add("claude", "work")
	b.syncShims(exe)
	want := []string{"claude-work.exe", "claude.exe", "codex.exe", "pi.exe"}
	if got := b.shimNames(); !slices.Equal(got, want) {
		t.Errorf("launchers = %q, want %q", got, want)
	}
}

func TestSyncShimsFollowsRenameAndRemoval(t *testing.T) {
	b, exe := shimBed(t, "linux")
	b.add("claude", "work")
	b.syncShims(exe)
	if _, err := b.m.Rename("claude", "work", "office"); err != nil {
		t.Fatal(err)
	}
	done := b.syncShims(exe)
	if !slices.Equal(done.Created, []string{"claude-office"}) || !slices.Equal(done.Removed, []string{"claude-work"}) {
		t.Errorf("rename: %+v", done)
	}
	if _, err := b.m.Remove(t.Context(), RemoveRequest{Harness: "claude", Name: "office", Apply: true}); err != nil {
		t.Fatal(err)
	}
	b.syncShims(exe)
	if got := b.shimNames(); !slices.Equal(got, []string{"claude", "codex", "pi"}) {
		t.Errorf("after removal: %q", got)
	}
}

func TestSyncShimsRefreshesLaunchersOfAnotherProgram(t *testing.T) {
	b, exe := shimBed(t, "linux")
	b.syncShims(exe)
	moved := b.program(b.path("ax-new"), "ax")
	done := b.syncShims(moved)
	if !slices.Equal(done.Refreshed, []string{"claude", "codex", "pi"}) {
		t.Fatalf("refreshed = %q", done.Refreshed)
	}
	status, err := b.m.CheckShims(moved, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, state := range status.Shims {
		if state != ShimCurrent {
			t.Errorf("%s is %s after the refresh", name, state)
		}
	}
}

func TestSyncShimsLeavesAFileItDidNotMake(t *testing.T) {
	b, exe := shimBed(t, "linux")
	mine := b.write("shims/claude", "the user's own script")
	done := b.syncShims(exe)
	if got, _ := os.ReadFile(mine); string(got) != "the user's own script" {
		t.Errorf("the user's file was overwritten: %q", got)
	}
	if len(done.Warnings) != 1 || !strings.Contains(done.Warnings[0], "not an ax launcher") {
		t.Errorf("warnings = %q", done.Warnings)
	}
	receipt, _ := b.m.loadShimReceipt()
	if slices.Contains(receipt.Names, "claude") {
		t.Errorf("the receipt claims a file ax did not make: %q", receipt.Names)
	}
	removed, err := b.m.RemoveShims()
	if err != nil || slices.Contains(removed, "claude") {
		t.Fatalf("RemoveShims = %q, %v", removed, err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("uninstall removed the user's file: %v", err)
	}
	if _, err := os.Stat(b.m.shimDir); err != nil {
		t.Errorf("a directory with the user's file was removed: %v", err)
	}
}

func TestRemoveShimsDeletesEveryRecordedLauncherAndTheDirectory(t *testing.T) {
	b, exe := shimBed(t, "linux")
	b.add("claude", "work")
	b.syncShims(exe)
	removed, err := b.m.RemoveShims()
	if err != nil || !slices.Equal(removed, []string{"claude", "claude-work", "codex", "pi"}) {
		t.Fatalf("removed = %q, %v", removed, err)
	}
	for _, path := range []string{b.m.shimDir, b.m.shimReceiptFile()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
	if again, err := b.m.RemoveShims(); err != nil || len(again) != 0 {
		t.Errorf("a second removal = %q, %v; want nothing", again, err)
	}
	if _, err := os.Stat(exe); err != nil {
		t.Errorf("removing launchers touched the ax program: %v", err)
	}
}

func TestCheckShimsReportsStateAndWhereTheDirectoryStandsOnPath(t *testing.T) {
	b, exe := shimBed(t, "linux")
	b.add("claude", "work")
	b.syncShims(exe)
	if err := os.Remove(filepath.Join(b.m.shimDir, "claude-work")); err != nil {
		t.Fatal(err)
	}
	stale := b.program(b.path("ax-old"), "ax")
	if err := os.Remove(filepath.Join(b.m.shimDir, "pi")); err != nil {
		t.Fatal(err)
	}
	if err := makeShim(stale, filepath.Join(b.m.shimDir, "pi")); err != nil {
		t.Skipf("no links here: %v", err)
	}
	b.program(b.path("local-bin"), "claude")
	list := string(os.PathListSeparator)

	tests := []struct {
		name     string
		path     string
		onPath   bool
		shadowed []string
	}{
		{"absent", b.path("bin"), false, nil},
		{"first", b.m.shimDir + list + b.path("local-bin"), true, nil},
		{"behind the real program", b.path("local-bin") + list + b.m.shimDir, true, []string{"claude"}},
		{"empty", "", false, nil},
	}
	for _, test := range tests {
		status, err := b.m.CheckShims(exe, test.path)
		if err != nil {
			t.Fatal(err)
		}
		if status.OnPath != test.onPath || !slices.Equal(status.Shadowed, test.shadowed) {
			t.Errorf("%s: on path %v, shadowed %q; want %v, %q", test.name, status.OnPath, status.Shadowed, test.onPath, test.shadowed)
		}
		if status.Healthy() {
			t.Errorf("%s: healthy with a missing and a stale launcher", test.name)
		}
	}
	status, _ := b.m.CheckShims(exe, "")
	if status.Shims["claude-work"] != ShimMissing || status.Shims["pi"] != ShimStale || status.Shims["claude"] != ShimCurrent {
		t.Errorf("states = %v", status.Shims)
	}
	b.syncShims(exe)
	if status, _ := b.m.CheckShims(exe, b.m.shimDir); !status.Healthy() {
		t.Errorf("after a sync with the directory on PATH: %+v", status)
	}
}

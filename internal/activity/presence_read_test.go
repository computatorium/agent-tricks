package activity

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/awake"
)

func TestStalePresenceIsIgnoredAndRemoved(t *testing.T) {
	f := newFixture(t)
	mark := func(session string, state LiveState, seen time.Time) {
		t.Helper()
		err := Mark(f.hook, "claude", session, func(p *Presence) { p.State = state; p.Dir = "/w" }, seen)
		if err != nil {
			t.Fatal(err)
		}
	}
	mark("idle", LiveIdle, epoch.Add(-time.Minute))
	mark("work", LiveWorking, epoch.Add(-time.Second))
	mark("wait", LiveWaiting, epoch.Add(-time.Hour))
	mark("stale", LiveWorking, epoch.Add(-awake.SessionTTL-time.Second))
	legacyNew := filepath.Join(f.hook, "0123456789abcdef")
	legacyOld := filepath.Join(f.hook, "fedcba9876543210")
	for _, path := range []string{legacyNew, legacyOld} {
		if err := os.WriteFile(path, []byte("1700000000000000000"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(legacyNew, epoch, epoch); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(legacyOld, epoch, epoch.Add(-awake.SessionTTL-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.hook, ".mark-1"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := read(t, f.reader(""))
	var got []string
	for _, l := range o.Live {
		got = append(got, l.Session+":"+string(l.State))
	}
	if want := "wait:waiting,work:working,idle:idle"; strings.Join(got, ",") != want {
		t.Errorf("live = %v, want %s", got, want)
	}
	if o.Live[0].Harness != "claude" || o.Live[0].Project != "/w" {
		t.Errorf("live[0] = %+v", o.Live[0])
	}
	for path, kept := range map[string]bool{Path(f.hook, "claude", "stale"): false, legacyOld: false, legacyNew: true, Path(f.hook, "claude", "idle"): true} {
		if _, err := os.Stat(path); (err == nil) != kept {
			t.Errorf("%s: kept = %v, want %v", filepath.Base(path), err == nil, kept)
		}
	}
}

// TestAReplacedPresenceFileIsReadAgain covers the inode check: a hook replaces
// the file by rename, which can keep its size and, on coarse clocks, its time.
func TestAReplacedPresenceFileIsReadAgain(t *testing.T) {
	f := newFixture(t)
	if err := Mark(f.hook, "claude", "s1", func(p *Presence) { p.State = LiveWorking }, epoch); err != nil {
		t.Fatal(err)
	}
	path := Path(f.hook, "claude", "s1")
	r := f.reader("")
	read(t, r)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Mark(f.hook, "claude", "s1", func(p *Presence) { p.State = LiveWaiting; p.Since = epoch }, epoch); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if o := read(t, r); len(o.Live) != 1 || o.Live[0].State != LiveWaiting {
		t.Errorf("live = %+v, want the replaced file's waiting state", o.Live)
	}
}

func TestHooksComeFromInstallReceipts(t *testing.T) {
	f := newFixture(t)
	receipts := map[string]string{
		"hooks-claude.json": `{"host":"claude","files":[{"path":"/x","events":["stop"]}]}`,
		"hooks-codex.json":  `{"host":"codex","path":"/y","events":["prompt"]}`,
		"hooks-pi.json":     `{"host":"pi","files":[]}`,
		"hooks-zed.json":    `not json`,
		"install.lock":      ``,
	}
	for name, body := range receipts {
		if err := os.WriteFile(filepath.Join(f.receipts, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := f.reader("")
	if got := read(t, r).Hooks; !slices.Equal(got, []string{"claude", "codex"}) {
		t.Errorf("hooks = %v, want claude and codex", got)
	}
	if err := os.Remove(filepath.Join(f.receipts, "hooks-claude.json")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, r).Hooks; !slices.Equal(got, []string{"codex"}) {
		t.Errorf("after hook off: hooks = %v", got)
	}
}

func TestRenameIsRetriedWhereAskedTo(t *testing.T) {
	busy := errors.New("in use")
	for _, tc := range []struct {
		attempts, failures int
		ok                 bool
	}{{1, 0, true}, {1, 1, false}, {2, 1, true}, {2, 2, false}} {
		calls := 0
		rename := func(string, string) error {
			calls++
			if calls <= tc.failures {
				return busy
			}
			return nil
		}
		err := renameRetrying("a", "b", rename, tc.attempts)
		if (err == nil) != tc.ok {
			t.Errorf("%d attempts, %d failures: err = %v", tc.attempts, tc.failures, err)
		}
	}
}

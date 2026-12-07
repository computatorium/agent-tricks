package logs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveDiscoveryTracksActiveAndResumedLogs(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	config := e.options(false)
	config.LiveScan, config.Now = true, func() time.Time { return now }
	cold := e.appendJSONL(t, ".pi/agent/sessions/p/old.jsonl", piRow("old"))
	old := now.Add(-24 * time.Hour)
	if err := os.Chtimes(cold, old, old); err != nil {
		t.Fatal(err)
	}
	e.appendJSONL(t, ".pi/agent/sessions/p/live.jsonl", piRow("live"))
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	// Old and active files share a directory. No membership change happens
	// when either file grows, so discovery must distinguish their deadlines.
	e.appendJSONL(t, ".pi/agent/sessions/p/live.jsonl", piRow("live-2"))
	e.appendJSONL(t, ".pi/agent/sessions/p/old.jsonl", piRow("old-2"))
	now = now.Add(time.Second)
	scan(t, s)
	contains := func(id string) bool {
		for _, e := range s.Events() {
			if e.UID == id {
				return true
			}
		}
		return false
	}
	if !contains("live-2") {
		t.Fatalf("active append missing: %+v", s.Events())
	}
	e.appendJSONL(t, ".pi/agent/sessions/new-project/new.jsonl", piRow("new"))
	scan(t, s)
	if !contains("new") {
		t.Fatalf("new directory missing: %+v", s.Events())
	}
	now = now.Add(coldScanInterval)
	scan(t, s)
	if len(s.Events()) != 5 {
		t.Fatalf("resumed archive: %d events", len(s.Events()))
	}
	if err := os.Remove(cold); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	if len(s.Events()) != 3 {
		t.Fatalf("deleted archive: %d events", len(s.Events()))
	}
}

func TestLiveDiscoveryNeverFollowsReplacedChild(t *testing.T) {
	e := newEnv(t)
	log := e.appendJSONL(t, ".pi/agent/sessions/project/inside.jsonl", piRow("inside"))
	out := e.appendJSONL(t, "outside/inside.jsonl", piRow("outside"))
	config := e.options(false)
	config.LiveScan = true
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	if err := os.RemoveAll(filepath.Dir(log)); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Dir(out), filepath.Dir(log))
	scan(t, s)
	if len(s.Events()) != 0 {
		t.Fatalf("read through directory symlink: %+v", s.Events())
	}
}

func BenchmarkArchivedLogScan(b *testing.B) {
	home := b.TempDir()
	dir := filepath.Join(home, ".pi", "agent", "sessions", "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	for i := range 1000 {
		path := filepath.Join(dir, fmt.Sprintf("%d.jsonl", i))
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			b.Fatal(err)
		}
		if i != 999 {
			old := now.Add(-24 * time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				b.Fatal(err)
			}
		}
	}
	for _, mode := range []struct {
		name string
		live bool
	}{{"full", false}, {"live", true}} {
		b.Run(mode.name, func(b *testing.B) {
			cfg := Options{Home: home, GOOS: "linux", LiveScan: mode.live, Now: func() time.Time { return now.Add(time.Minute) }}
			store, err := Open(cfg)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := store.Scan(context.Background(), nil); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := store.Scan(context.Background(), nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

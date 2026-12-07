package logs

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func TestAppendedLinesAreReadAndPartialLinesWait(t *testing.T) {
	e := newEnv(t)
	path := e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	s := e.scan(t, false)
	if len(s.Events()) != 1 {
		t.Fatalf("got %d events", len(s.Events()))
	}
	whole := `{"type":"message","message":{"role":"assistant","model":"m","responseId":"r2","timestamp":1700000000000,"usage":{"input":1}}}`
	appendBytes(t, path, whole[:20])
	if scan(t, s) {
		t.Error("a half-written line counted as a change")
	}
	appendBytes(t, path, whole[20:]+"\n")
	if !scan(t, s) {
		t.Error("the completed line was not a change")
	}
	if len(s.Events()) != 2 {
		t.Errorf("got %d events, want 2", len(s.Events()))
	}
}

func appendBytes(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// countOpens makes the store count how many files it opens.
func countOpens(s *Store) *atomic.Int64 {
	var opens atomic.Int64
	s.open = func(path string) (*os.File, error) {
		opens.Add(1)
		return os.Open(path)
	}
	return &opens
}

func TestCacheRoundTripAndRemovedFiles(t *testing.T) {
	e := newEnv(t)
	path := e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	s := e.scan(t, true)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.cache, usage.EventsCacheName)); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	again := e.open(t, true)
	opens := countOpens(again)
	scan(t, again)
	if opens.Load() != 0 {
		t.Errorf("unchanged file was re-read %d times", opens.Load())
	}
	if len(again.Events()) != 1 {
		t.Errorf("got %d events from the cache", len(again.Events()))
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !scan(t, again) || len(again.Events()) != 0 {
		t.Errorf("deleted file not forgotten: %d events", len(again.Events()))
	}
}

func TestSecondScanOfUnchangedFilesOpensNoFile(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", claudeRow("m1", 1))
	s := e.open(t, false)
	opens := countOpens(s)
	scan(t, s)
	if opens.Load() != 2 {
		t.Fatalf("first scan opened %d files, want 2", opens.Load())
	}
	before := s.Events()
	generation := s.Generation()
	if scan(t, s) || opens.Load() != 2 {
		t.Errorf("second scan changed or opened files (opens %d)", opens.Load())
	}
	if s.Generation() != generation {
		t.Error("generation moved without a change")
	}
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r2"))
	scan(t, s)
	if len(before) != 1+1 || len(s.Events()) != 3 {
		t.Errorf("events before %d after %d", len(before), len(s.Events()))
	}
	if len(before) != 2 {
		t.Error("the earlier slice was modified")
	}
}

func BenchmarkScanUnchanged(b *testing.B) {
	dir := b.TempDir()
	e := &env{home: dir, vars: map[string]string{}}
	line := []byte(`{"type":"message","message":{"role":"assistant","model":"m","responseId":"r","timestamp":1700000000000,"usage":{"input":1}}}` + "\n")
	for i := range 50 {
		path := filepath.Join(dir, ".pi/agent/sessions", "p", string(rune('a'+i%26))+string(rune('a'+i/26))+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, line, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	s, err := Open(e.options(false))
	if err != nil {
		b.Fatal(err)
	}
	if _, err := s.Scan(context.Background(), nil); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		if _, err := s.Scan(context.Background(), nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFileRewrittenWithoutUsageDropsItsEvents(t *testing.T) {
	e := newEnv(t)
	path := e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"), piRow("r2"))
	s := e.scan(t, false)
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !scan(t, s) || len(s.Events()) != 0 {
		t.Errorf("events after rewrite: %d", len(s.Events()))
	}
}

func TestTruncatedFileIsReadAgain(t *testing.T) {
	e := newEnv(t)
	path := e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"), piRow("r2"))
	s := e.scan(t, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r3"))
	scan(t, s)
	events := s.Events()
	if len(events) != 1 || events[0].UID != "r3" {
		t.Errorf("events = %+v", events)
	}
}

func TestWholeFileFormatsAreReadAgainOnChange(t *testing.T) {
	e := newEnv(t)
	body := func(input int) []byte {
		return []byte(`{"messages":[{"id":"g1","timestamp":"2026-01-02T03:04:05Z","tokens":{"input":` + string(rune('0'+input)) + `}}]}`)
	}
	path := e.writeFile(t, ".gemini/tmp/p/chats/session-1.json", body(1))
	s := e.scan(t, false)
	if err := os.WriteFile(path, body(2), 0o644); err != nil {
		t.Fatal(err)
	}
	// The replacement has the same length and may share a filesystem clock tick.
	stamp := time.Unix(1_700_000_055, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if !scan(t, s) || s.Events()[0].Input != 2 {
		t.Errorf("events = %+v", s.Events())
	}
}

func TestUnusableCacheFilesAreIgnored(t *testing.T) {
	record := func(mutate func(*fileRec)) []byte {
		rec := &fileRec{Harness: "pi", Root: "/r", Size: 10, Offset: 5,
			Records: []record{{Time: 1_700_000_000_000, Provider: "p", Model: "cached", UID: "other"}}}
		mutate(rec)
		data, err := encodeFiles(map[string]*fileRec{"/x": rec})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	good := record(func(*fileRec) {})
	cases := map[string][]byte{
		"empty": nil, "array": []byte("[]"), "null": []byte("null"), "truncated json": []byte("{"),
		"magic only": cacheMagic, "other version": append(slices.Clone(cacheMagic), 99, 0),
		"trailing data":       append(slices.Clone(good), 7),
		"half the file":       good[:len(good)/2],
		"last byte gone":      good[:len(good)-1],
		"unknown harness":     record(func(r *fileRec) { r.Harness = "nope" }),
		"offset past size":    record(func(r *fileRec) { r.Offset = 50 }),
		"event without time":  record(func(r *fileRec) { r.Records[0].Time = 0 }),
		"event without model": record(func(r *fileRec) { r.Records[0].Model = "" }),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
			if err := os.MkdirAll(e.cache, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(e.cache, usage.EventsCacheName), data, 0o644); err != nil {
				t.Fatal(err)
			}
			events := e.scan(t, true).Events()
			if len(events) != 1 || events[0].UID != "r1" {
				t.Errorf("events = %+v, want only the one from the log", events)
			}
		})
	}
}

func TestEveryTruncationOfACacheIsRejected(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"), piRow("r2"))
	s := e.scan(t, false)
	data, err := encodeFiles(s.files)
	if err != nil {
		t.Fatal(err)
	}
	for n := range len(data) {
		if _, err := decodeFiles(data[:n]); err == nil {
			t.Fatalf("a cache cut at %d of %d bytes was accepted", n, len(data))
		}
	}
	if _, err := decodeFiles(data); err != nil {
		t.Fatalf("whole cache rejected: %v", err)
	}
}

func TestWithoutCacheNothingIsReadOrWritten(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	if err := os.MkdirAll(e.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	// A cache holding a different event proves it is not read.
	bogusFile := &fileRec{Harness: "pi", Size: 1, Offset: 1, Records: []record{{Time: 5, Provider: "p", Model: "cached"}}}
	bogusBytes, err := encodeFiles(map[string]*fileRec{"x": bogusFile})
	if err != nil {
		t.Fatal(err)
	}
	bogus := string(bogusBytes)
	if err := os.WriteFile(filepath.Join(e.cache, usage.EventsCacheName), []byte(bogus), 0o644); err != nil {
		t.Fatal(err)
	}
	s := e.scan(t, false)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if events := s.Events(); len(events) != 1 || events[0].Model == "cached" {
		t.Errorf("events = %+v", events)
	}
	data, err := os.ReadFile(filepath.Join(e.cache, usage.EventsCacheName))
	if err != nil || string(data) != bogus {
		t.Errorf("cache was written: %q %v", data, err)
	}
}

func TestSaveWritesOnlyWhenSomethingChanged(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	s := e.scan(t, true)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(e.cache, usage.EventsCacheName)
	if err := os.Remove(cache); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); err == nil {
		t.Error("an unchanged store rewrote the cache")
	}
}

func TestDedupeAcrossFilesKeepsTheMostOutputPerHarness(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".claude/projects/a/x.jsonl", claudeRow("same", 5))
	e.appendJSONL(t, ".claude/projects/b/y.jsonl", claudeRow("same", 9))
	e.appendJSONL(t, ".pi/agent/sessions/p/z.jsonl", piRow("same"))
	events := e.scan(t, false).Events()
	if len(events) != 2 {
		t.Fatalf("got %d events", len(events))
	}
	for _, ev := range events {
		if ev.Harness == "claude" && ev.Output != 9 {
			t.Errorf("kept output %d, want 9", ev.Output)
		}
	}
}

func TestSessionFallsBackToThePath(t *testing.T) {
	e := newEnv(t)
	path := e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	if got := e.scan(t, false).Events()[0].Session; got != path {
		t.Errorf("session = %q, want %q", got, path)
	}
}

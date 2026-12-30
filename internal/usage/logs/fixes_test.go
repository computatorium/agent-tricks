package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

// The same Codex data directory spelled two ways is one root, and a copy
// of a request in another file counts once.
func TestCodexRequestsAreNotCountedTwice(t *testing.T) {
	e := newEnv(t)
	meta := obj{"type": "session_meta", "payload": obj{"id": "thread-1"}}
	model := obj{"type": "turn_context", "payload": obj{"model": "gpt-x"}}
	e.appendJSONL(t, ".codex/sessions/a.jsonl", meta, model, codexCount(110, 100, 60, 10))
	e.appendJSONL(t, ".codex/sessions/forked/b.jsonl", meta, model, codexCount(110, 100, 60, 10), codexCount(230, 100, 0, 20))
	e.vars["CODEX_HOME"] = e.path(".codex") + "/"
	opts := e.options(false)
	opts.ExtraDirs = map[string][]string{"codex": {e.path(".codex")}}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	if got := len(s.Events()); got != 2 {
		t.Errorf("%d events, want 2 (one per cumulative total)", got)
	}
	if roots := opts.dataDirs(mustAdapter(t, s, "codex")); len(roots) != 1 {
		t.Errorf("roots %v, want one", roots)
	}
}

func mustAdapter(t *testing.T, s *Store, id string) Adapter {
	t.Helper()
	a, ok := s.adapter(id)
	if !ok {
		t.Fatalf("no adapter %s", id)
	}
	return a
}

// A log replaced by a longer file is read from the start.
func TestReplacedLogIsNotResumed(t *testing.T) {
	e := newEnv(t)
	path := e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("old1"), piRow("old2"))
	s := e.scan(t, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("new1"), piRow("new2"), piRow("new3"))
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	var uids []string
	for _, ev := range s.Events() {
		uids = append(uids, ev.UID)
	}
	if strings.Join(uids, ",") != "new1,new2,new3" {
		t.Errorf("events %v: stale records stayed", uids)
	}
}

// A link to a log outside the tree is not followed.
func TestSymlinkedLogIsNotFollowed(t *testing.T) {
	e := newEnv(t)
	outside := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	if err := os.WriteFile(outside, append(ordered(piRow("x")), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(e.path(".pi/agent/sessions/p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, e.path(".pi/agent/sessions/p/link.jsonl")); err != nil {
		t.Skip("symbolic links are not available:", err)
	}
	if got := len(e.scan(t, false).Events()); got != 0 {
		t.Errorf("%d events read through a link", got)
	}
}

// Oversized counts cannot overflow a sum, a negative recorded cost is
// not accepted, and an oversized line is skipped.
func TestHostileValuesAreBounded(t *testing.T) {
	e := newEnv(t)
	row := piRow("big")
	row["message"].(obj)["usage"] = obj{"input": 4.0e18, "output": 4.0e18, "cacheRead": 4.0e18, "cost": -5}
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", row)
	path := e.path(".pi/agent/sessions/p/a.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(strings.Repeat("x", maxLine+10) + "\n")
	f.Close()
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("after"))
	events := e.scan(t, false).Events()
	if len(events) != 2 {
		t.Fatalf("%d events, want the big one and the one after the long line", len(events))
	}
	for _, ev := range events {
		if ev.UID == "big" && (ev.Tokens() < 0 || ev.Input != 0 || ev.HasCost) {
			t.Errorf("event %+v", ev)
		}
	}
}

// A splice index in a Copilot log replaces the requests from there on.
func TestCopilotSpliceIndex(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".config/Code/User/workspaceStorage/w1/chatSessions/s1.jsonl",
		obj{"kind": 0, "v": obj{"sessionId": "c", "requests": []any{}}},
		obj{"kind": 2, "k": []any{"requests"}, "v": []any{
			obj{"requestId": "a", "timestamp": 1_773_101_278_772, "modelId": "m"},
			obj{"requestId": "b", "timestamp": 1_773_101_278_773, "modelId": "m"}}},
		obj{"kind": 2, "k": []any{"requests"}, "i": 1, "v": []any{
			obj{"requestId": "b2", "timestamp": 1_773_101_278_774, "modelId": "m"}}},
		obj{"kind": 1, "k": []any{"requests", 1, "result"}, "v": obj{"usage": obj{"promptTokens": 5}}})
	events := e.scan(t, false).Events()
	if len(events) != 1 || events[0].UID != "b2" {
		t.Errorf("events %+v", events)
	}
}

func TestProvidersComeFromTheRegistry(t *testing.T) {
	for model, want := range map[string]string{"deepseek-chat": "deepseek", "grok-4": "xai", "kimi-k2": "moonshot", "claude-x": "anthropic"} {
		if got := providerOf(model, ""); got != want {
			t.Errorf("providerOf(%q) = %q, want %q", model, got, want)
		}
	}
}

func TestEventsCacheIsNamedForWhatItIs(t *testing.T) {
	if usage.EventsCacheName != "events.bin" {
		t.Errorf("name %q", usage.EventsCacheName)
	}
}

func TestSimultaneousRejectionsAreCountedPerLoginDirectory(t *testing.T) {
	e := newEnv(t)
	hit := obj{"type": "assistant", "timestamp": "2026-01-02T03:10:00Z", "apiError": "usage_limit_reached",
		"message":        obj{"model": "claude-x", "usage": obj{"output_tokens": 1}},
		"apiErrorParams": obj{"rate_limit_info": obj{"rateLimitType": "five_hour", "resetsAt": 1_800_000_000}}}
	e.appendJSONL(t, ".claude/projects/a/first.jsonl", hit)
	e.appendJSONL(t, ".claude/projects/b/second.jsonl", hit)
	e.appendJSONL(t, "work/projects/b/second.jsonl", hit)
	opts := e.options(false)
	opts.ExtraDirs = map[string][]string{"claude": {e.path("work")}}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	hits := s.LimitHits()
	if len(hits) != 2 || hits[0].Root == hits[1].Root || hits[0].Harness != "claude" {
		t.Fatalf("got %+v", hits)
	}
}

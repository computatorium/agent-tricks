package logs

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"agenttricks/internal/usage"
)

type env struct {
	home  string
	cache string
	vars  map[string]string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	return &env{home: filepath.Join(dir, "home"), cache: filepath.Join(dir, "cache"), vars: map[string]string{}}
}

func (e *env) options(useCache bool) Options {
	return Options{
		Home: e.home, GOOS: "linux", CacheDir: e.cache, UseCache: useCache,
		Env:      func(name string) string { return e.vars[name] },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
	}
}

func (e *env) open(t *testing.T, useCache bool) *Store {
	t.Helper()
	s, err := Open(e.options(useCache))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func (e *env) scan(t *testing.T, useCache bool) *Store {
	t.Helper()
	s := e.open(t, useCache)
	scan(t, s)
	return s
}

func scan(t *testing.T, s *Store) bool {
	t.Helper()
	changed, err := s.Scan(context.Background(), nil)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return changed
}

func (e *env) path(rel string) string { return filepath.Join(e.home, filepath.FromSlash(rel)) }

// appendJSONL appends rows to a file, creating its directories.
func (e *env) appendJSONL(t *testing.T, rel string, rows ...any) string {
	t.Helper()
	path := e.path(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, row := range rows {
		if _, err := f.Write(append(ordered(row), '\n')); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func (e *env) writeFile(t *testing.T, rel string, data []byte) string {
	t.Helper()
	path := e.path(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type obj = map[string]any

func piRow(id string) obj {
	return obj{"type": "message", "message": obj{"role": "assistant", "model": "m", "responseId": id,
		"timestamp": 1_700_000_000_000, "usage": obj{"input": 1}}}
}

func claudeRow(uid string, output int) obj {
	return obj{"type": "assistant", "timestamp": "2026-01-02T03:04:05.000Z", "entrypoint": "claude-desktop",
		"message": obj{"id": uid, "model": "claude-x", "usage": obj{
			"input_tokens": 1, "output_tokens": output, "cache_read_input_tokens": 7, "cache_creation_input_tokens": 9,
			"cache_creation": obj{"ephemeral_1h_input_tokens": 4}}}}
}

func codexCount(total, in, cached, out int) obj {
	return obj{"timestamp": "2026-01-02T03:04:05.000Z", "type": "event_msg", "payload": obj{"type": "token_count", "info": obj{
		"total_token_usage": obj{"total_tokens": total},
		"last_token_usage":  obj{"input_tokens": in, "cached_input_tokens": cached, "output_tokens": out}}}}
}

func eventsOf(s usage.EventSource) []usage.Event { return s.Events() }

// ordered encodes a JSON value with the keys real logs put first (type, kind
// and payload) leading each object, because the parsers look for them at the
// start of a line. Other keys follow in sorted order.
func ordered(v any) []byte {
	priority := map[string]int{"timestamp": 0, "type": 1, "kind": 2, "k": 3, "payload": 4, "v": 5}
	switch x := v.(type) {
	case obj:
		keys := make([]string, 0, len(x))
		for key := range x {
			keys = append(keys, key)
		}
		slices.SortFunc(keys, func(a, b string) int {
			pa, oka := priority[a]
			pb, okb := priority[b]
			if !oka {
				pa = 100
			}
			if !okb {
				pb = 100
			}
			return cmp.Or(cmp.Compare(pa, pb), cmp.Compare(a, b))
		})
		out := []byte{'{'}
		for i, key := range keys {
			if i > 0 {
				out = append(out, ',')
			}
			name, _ := json.Marshal(key)
			out = append(append(out, name...), ':')
			out = append(out, ordered(x[key])...)
		}
		return append(out, '}')
	case []any:
		out := []byte{'['}
		for i, item := range x {
			if i > 0 {
				out = append(out, ',')
			}
			out = append(out, ordered(item)...)
		}
		return append(out, ']')
	}
	data, _ := json.Marshal(v) // scalars always encode
	return data
}

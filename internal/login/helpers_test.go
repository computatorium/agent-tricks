package login

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/secret"
	"agenttricks/internal/testenv"
)

// TestMain confines the tests to a temporary directory.
func TestMain(m *testing.M) { testenv.Main(m) }

// fakeStore is a secure store in a map.
type fakeStore struct {
	mu      sync.Mutex
	entries map[secret.Key][]byte
	labels  map[secret.Key]string
}

func newFakeStore() *fakeStore {
	return &fakeStore{entries: map[secret.Key][]byte{}, labels: map[secret.Key]string{}}
}

func (f *fakeStore) Get(_ context.Context, k secret.Key) (secret.Secret, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.entries[k]
	if !ok {
		return secret.Secret{}, secret.ErrNotFound
	}
	return secret.New(v), nil
}

func (f *fakeStore) Put(_ context.Context, k secret.Key, s secret.Secret, label string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[k], f.labels[k] = s.Bytes(), label
	return nil
}

func (f *fakeStore) Delete(_ context.Context, k secret.Key) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.entries, k)
	return nil
}

// bed is a hermetic Manager over a temporary home.
type bed struct {
	t       testing.TB
	m       *Manager
	store   *fakeStore
	home    string
	env     map[string]string
	running map[string]bool // process names pgrep finds
}

func newBed(t testing.TB, goos string) *bed {
	t.Helper()
	testenv.Check(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bed{t: t, store: newFakeStore(), home: home, env: map[string]string{}, running: map[string]bool{}}
	b.m, err = New(Options{
		Home: home, GOOS: goos, User: "tester",
		Lookup:    func(name string) (string, bool) { v, ok := b.env[name]; return v, ok },
		ConfigDir: filepath.Join(home, "config"), StateDir: filepath.Join(home, "state"), ShimDir: filepath.Join(home, "shims"),
		Project: filepath.Join(home, "project"), Store: b.store,
		Run: b.processes, Now: func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// processes answers pgrep and tasklist from the running set.
func (b *bed) processes(_ context.Context, argv []string) ([]byte, error) {
	name := argv[len(argv)-1]
	if argv[0] == "tasklist" {
		name = strings.TrimSuffix(strings.TrimPrefix(argv[2], "IMAGENAME eq "), ".exe")
	}
	if b.running[name] {
		return []byte(`"` + name + `.exe","4242"` + "\n"), nil
	}
	return nil, nil
}

func (b *bed) path(rel string) string { return filepath.Join(b.home, filepath.FromSlash(rel)) }

func (b *bed) write(rel, content string) string {
	b.t.Helper()
	path := b.path(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		b.t.Fatal(err)
	}
	return path
}

func (b *bed) read(rel string) (string, bool) {
	data, err := os.ReadFile(b.path(rel))
	return string(data), err == nil
}

func (b *bed) registry() *Registry {
	b.t.Helper()
	r, err := b.m.load()
	if err != nil {
		b.t.Fatal(err)
	}
	return r
}

func (b *bed) add(harness, name string) Added {
	b.t.Helper()
	added, err := b.m.Add(context.Background(), AddRequest{Harness: harness, Name: name})
	if err != nil {
		b.t.Fatalf("add %s %s: %v", harness, name, err)
	}
	return added
}

// where lists every place, store entry or file, that holds login.
func (b *bed) where(login string, files ...string) []string {
	var places []string
	b.store.mu.Lock()
	for k, v := range b.store.entries {
		if string(v) == login {
			places = append(places, k.String())
		}
	}
	b.store.mu.Unlock()
	for _, rel := range files {
		if content, ok := b.read(rel); ok && content == login {
			places = append(places, rel)
		}
	}
	slices.Sort(places)
	return places
}

// shaped checks the R14 form of err and that its hint holds hint.
func shaped(t testing.TB, err error, what, hint string) {
	t.Helper()
	var e *failure.Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v (%T) is not a failure.Error", err, err)
	}
	lines := failure.Lines(err)
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "ax: ") || !strings.Contains(lines[0], what) {
		t.Errorf("first line = %q, want it to hold %q", lines, what)
	}
	if hint != "" && (len(lines) < 2 || !strings.HasPrefix(lines[1], "hint: ") || !strings.Contains(lines[1], hint)) {
		t.Errorf("lines = %q, want a hint holding %q", lines, hint)
	}
}

// noSecret fails when any value's text or JSON holds the sentinel.
func noSecret(t *testing.T, sentinel string, values ...any) {
	t.Helper()
	for _, v := range values {
		data, _ := json.Marshal(v) // values that do not encode are still printed below
		text := fmt.Sprintf("%v %+v %s", v, v, data)
		if strings.Contains(text, sentinel) {
			t.Errorf("a secret leaked into %T: %s", v, text)
		}
	}
}

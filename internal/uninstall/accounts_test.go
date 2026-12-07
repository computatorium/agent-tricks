package uninstall

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agenttricks/internal/dirs"
	"agenttricks/internal/login"
	"agenttricks/internal/secret"
)

const (
	defaultLogin = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-default"}}`
	workLogin    = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-work"}}`
)

// fakeStore is a secure store in a map.
type fakeStore struct {
	mu      sync.Mutex
	entries map[secret.Key][]byte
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

func (f *fakeStore) Put(_ context.Context, k secret.Key, s secret.Secret, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[k] = s.Bytes()
	return nil
}

func (f *fakeStore) Delete(_ context.Context, k secret.Key) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.entries, k)
	return nil
}

func (f *fakeStore) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.entries)
}

// accountBed is a Claude Code home with a default login and a work account
// that holds the default place, so the default login is parked in the store.
type accountBed struct {
	t       *testing.T
	home    string
	store   *fakeStore
	manager *login.Manager
	running bool
}

func newAccountBed(t *testing.T) *accountBed {
	t.Helper()
	roots(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &accountBed{t: t, home: home, store: &fakeStore{entries: map[secret.Key][]byte{}}}
	b.manager, err = login.New(login.Options{
		Home: home, GOOS: "linux", User: "tester",
		Lookup:    func(string) (string, bool) { return "", false },
		ConfigDir: os.Getenv(dirs.ConfigVariable), StateDir: filepath.Join(os.Getenv(dirs.StateVariable), "accounts"),
		ShimDir: filepath.Join(os.Getenv(dirs.StateVariable), "shims"), Store: b.store, Run: b.processes,
	})
	if err != nil {
		t.Fatal(err)
	}
	b.write(".claude/settings.json", "{}")
	b.write(".claude/agents/reviewer.md", "x")
	b.write(".claude/.credentials.json", defaultLogin)
	if _, err := b.manager.Add(context.Background(), login.AddRequest{Harness: "claude", Name: "work"}); err != nil {
		t.Fatal(err)
	}
	b.write(".claude-work/.credentials.json", workLogin)
	b.write("ax", "the ax program")
	if _, err := b.manager.SyncShims(filepath.Join(home, "ax")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.manager.Use(context.Background(), "claude", "work", login.ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *accountBed) processes(_ context.Context, argv []string) ([]byte, error) {
	if b.running && argv[len(argv)-1] == "claude" {
		return []byte("4242\n"), nil
	}
	return nil, nil
}

func (b *accountBed) write(rel, content string) string {
	b.t.Helper()
	path := filepath.Join(b.home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		b.t.Fatal(err)
	}
	return path
}

func (b *accountBed) path(rel string) string { return filepath.Join(b.home, filepath.FromSlash(rel)) }

func (b *accountBed) uninstall(o Options) ([]string, error) {
	var lines []string
	o.Accounts = b.manager
	o.AwakeOff = func(context.Context) error { return nil }
	o.Report = func(line string) { lines = append(lines, line) }
	err := State(context.Background(), o)
	return lines, err
}

func TestUninstallDeletesEverySecretAndKeepsAccountDirectories(t *testing.T) {
	b := newAccountBed(t)
	if b.store.count() == 0 {
		t.Fatal("the bed parked no login, so the test proves nothing")
	}
	shimDir := b.manager.ShimDir()
	if entries, _ := os.ReadDir(shimDir); len(entries) == 0 {
		t.Fatal("the bed made no launchers")
	}
	lines, err := b.uninstall(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := b.store.count(); n != 0 {
		t.Errorf("%d secrets are left in the store", n)
	}
	if _, err := os.Stat(shimDir); err == nil {
		t.Error("the launcher directory is left")
	}
	if _, err := os.Stat(b.path(".claude-work")); err != nil {
		t.Errorf("the account directory was not kept: %v", err)
	}
	if _, err := os.Lstat(b.path(".claude-work/agents")); err == nil {
		t.Error("a shared link ax made is left in the kept account directory")
	}
	if _, err := os.Stat(b.path(".claude/agents/reviewer.md")); err != nil {
		t.Errorf("the shared target was touched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv(dirs.ConfigVariable), "accounts.json")); err == nil {
		t.Error("the registry is left")
	}
	if data, _ := os.ReadFile(b.path(".claude/.credentials.json")); string(data) != defaultLogin {
		t.Errorf("the default login was not put back where Claude Code reads it: %q", data)
	}
	if text := strings.Join(lines, "\n"); strings.Contains(text, "SENTINEL") {
		t.Errorf("a secret reached the report:\n%s", text)
	}
}

func TestDeleteAccountsRemovesTheDirectoriesAxMade(t *testing.T) {
	b := newAccountBed(t)
	if _, err := b.uninstall(Options{DeleteAccounts: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.path(".claude-work")); err == nil {
		t.Error("the account directory survives --delete-accounts")
	}
	if _, err := os.Stat(b.path(".claude")); err != nil {
		t.Errorf("the default directory was touched: %v", err)
	}
}

func TestAnAdoptedDirectoryIsNeverDeleted(t *testing.T) {
	b := newAccountBed(t)
	own := b.write("mine/notes.txt", "mine")
	if _, err := b.manager.Add(context.Background(), login.AddRequest{Harness: "claude", Name: "adopted", Adopt: filepath.Dir(own)}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.uninstall(Options{DeleteAccounts: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("a directory that was there before ax was deleted: %v", err)
	}
}

func TestUninstallRefusesWhileTheHarnessHoldsAnotherLogin(t *testing.T) {
	b := newAccountBed(t)
	b.running = true
	before := b.store.count()
	_, err := b.uninstall(Options{DeleteAccounts: true})
	if err == nil || !strings.Contains(err.Error(), "claude is running") {
		t.Fatalf("State = %v, want a refusal naming the running harness", err)
	}
	if b.store.count() != before {
		t.Error("a stored login was deleted although the default login could not be put back")
	}
	if _, err := os.Stat(b.path(".claude-work")); err != nil {
		t.Errorf("an account directory was deleted: %v", err)
	}
	b.running = false
	if _, err := b.uninstall(Options{}); err != nil {
		t.Fatalf("the uninstall does not succeed once the harness is closed: %v", err)
	}
}

func TestPreviewListsWhatUninstallWillDoAndDoesNone(t *testing.T) {
	b := newAccountBed(t)
	before := b.store.count()
	lines, err := PreviewAccounts(context.Background(), Options{Accounts: b.manager, DeleteAccounts: true})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{"will put the default claude login back",
		"will remove the launcher", "will remove the shared link", "will delete the account directory", "will remove the account registry"} {
		if !strings.Contains(text, want) {
			t.Errorf("the preview lacks %q:\n%s", want, text)
		}
	}
	// The parked default login goes back to its place and work's to its
	// directory, so no login is deleted.
	if strings.Contains(text, "will delete the stored login") {
		t.Errorf("the preview deletes a login that only moves:\n%s", text)
	}
	if strings.Contains(text, "SENTINEL") {
		t.Errorf("a secret reached the preview:\n%s", text)
	}
	if b.store.count() != before {
		t.Error("the preview changed the store")
	}
	if _, err := os.Stat(b.path(".claude-work")); err != nil {
		t.Errorf("the preview removed the account directory: %v", err)
	}
}

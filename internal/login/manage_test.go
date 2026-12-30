package login

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"agenttricks/internal/secret"
)

func TestAccountID(t *testing.T) {
	tests := []struct{ name, id string }{
		{"work", "work"},
		{"  Work Laptop ", "work-laptop"},
		{"a.b_c", "a.b_c"},
		{"Ümlaut", "-mlaut"},
	}
	for _, test := range tests {
		id, err := accountID(test.name)
		if err != nil || id != strings.Trim(test.id, "-") {
			t.Errorf("accountID(%q) = %q, %v; want %q", test.name, id, err, strings.Trim(test.id, "-"))
		}
	}
	for _, bad := range []string{"", "   ", "---", "Default"} {
		if _, err := accountID(bad); err == nil {
			t.Errorf("accountID(%q) succeeded", bad)
		}
	}
}

// claudeDefaults makes a default Claude directory with some shared parts,
// one of them reached through a chain of links.
func claudeDefaults(t *testing.T, b *bed) {
	t.Helper()
	b.write(".claude/settings.json", `{"theme":"dark"}`)
	b.write(".claude/rules/go.md", "rule")
	b.write("dotfiles/CLAUDE.md", "memory")
	if err := os.Symlink(b.path("dotfiles/CLAUDE.md"), b.path("dotfiles/link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b.path("dotfiles/link.md"), b.path(".claude/CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	b.write(".claude/history.jsonl", "private")
}

func TestUninstallPreservesReplacedSharedSettings(t *testing.T) {
	for _, replacement := range []string{"file", "retarget", "missing target"} {
		t.Run(replacement, func(t *testing.T) {
			b := newBed(t, "linux")
			target := b.write(".claude/settings.json", "default")
			added := b.add("claude", "work")
			link := filepath.Join(added.Account.Dir, "settings.json")
			if replacement == "missing target" {
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
				if replacement == "retarget" {
					if err := os.Symlink(b.write("other", "changed"), link); err != nil {
						t.Skip(err)
					}
				} else if err := os.WriteFile(link, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, apply := range []bool{false, true} {
				plan, err := b.m.Teardown(t.Context(), TeardownRequest{Apply: apply})
				if err != nil || slices.Contains(plan.Links, link) != (replacement == "missing target") {
					t.Fatalf("preview/apply=%v: %v %v", apply, plan.Links, err)
				}
			}
			if replacement != "missing target" {
				data, err := os.ReadFile(link)
				if err != nil || string(data) != "changed" {
					t.Fatalf("replacement lost: %v", err)
				}
			} else if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Fatal("dangling owned link retained")
			}
		})
	}
}

func TestAddMakesDirectoryLinksAndReceipt(t *testing.T) {
	b := newBed(t, "linux")
	claudeDefaults(t, b)
	added := b.add("claude", "Work")
	dir := b.path(".claude-work")
	if added.Account.ID != "work" || added.Account.Nickname != "Work" || added.Account.Dir != dir {
		t.Fatalf("account = %+v", added.Account)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v, %v", info, err)
	}
	for _, rel := range []string{"settings.json", "rules", "CLAUDE.md"} {
		target, err := os.Readlink(filepath.Join(dir, rel))
		if err != nil || !filepath.IsAbs(target) {
			t.Errorf("%s link = %q, %v; want an absolute link", rel, target, err)
			continue
		}
		if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			t.Errorf("%s links to %s, which is itself a link: chains break Claude's writer", rel, target)
		}
	}
	if target, _ := os.Readlink(filepath.Join(dir, "CLAUDE.md")); target != b.path("dotfiles/CLAUDE.md") {
		t.Errorf("CLAUDE.md links to %q, want the end of the chain", target)
	}
	if _, err := os.Lstat(filepath.Join(dir, "history.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Error("history was shared; it stays per account")
	}
	if !slices.Contains(added.Skipped, "agents") || slices.Contains(added.Skipped, "rules") {
		t.Errorf("skipped = %v", added.Skipped)
	}
	if strings.Join(added.Login, " ") != "claude auth login" || added.Env["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("login = %v with %v", added.Login, added.Env)
	}
	receipt, ok, err := b.m.Receipt("claude", "work")
	if err != nil || !ok || !receipt.CreatedDir || len(receipt.Links) != 3 {
		t.Fatalf("receipt = %+v, %v, %v", receipt, ok, err)
	}
	if r := b.registry(); len(r.Accounts) != 1 || r.Accounts[0].Dir != dir {
		t.Errorf("registry = %+v", r.Accounts)
	}
}

func TestAddRefusals(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	_, err := b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "WORK"})
	shaped(t, err, `cannot add "WORK"`, "ax account list claude")
	if err := os.MkdirAll(b.path(".claude-home"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "home"})
	shaped(t, err, "already exists", "--adopt "+b.path(".claude-home"))
	if r := b.registry(); len(r.Accounts) != 1 {
		t.Errorf("a failed add was registered: %+v", r.Accounts)
	}
	_, err = b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "x", Share: []string{"setings.json"}})
	shaped(t, err, "unknown Claude Code shared part", "settings.json")
}

func TestAddSharesWhatIsAskedAndWhatIsNeeded(t *testing.T) {
	b := newBed(t, "linux")
	for _, rel := range []string{".pi/agent/bin/pi", ".pi/agent/settings.json", ".pi/agent/npm/x", ".pi/agent/skills/s.md"} {
		b.write(rel, "x")
	}
	added, err := b.m.Add(context.Background(), AddRequest{Harness: "pi", Name: "w", Share: []string{"settings.json"}})
	if err != nil {
		t.Fatal(err)
	}
	var linked []string
	for _, link := range added.Links {
		linked = append(linked, filepath.Base(link.Path))
	}
	slices.Sort(linked)
	if strings.Join(linked, " ") != "bin npm settings.json" {
		t.Errorf("linked = %v; want the asked part plus what Pi needs", linked)
	}
}

func TestAddOnWindowsFallsBackToJunctionsAndCopies(t *testing.T) {
	b := newBed(t, "windows")
	claudeDefaults(t, b)
	var junctions []string
	b.m.links = linker{
		symlink: func(string, string) error { return &os.LinkError{Op: "symlink", Err: os.ErrPermission} },
		junction: func(target, path string) error {
			junctions = append(junctions, target)
			return os.Mkdir(path, 0o700)
		},
	}
	added := b.add("claude", "work")
	kinds := map[string]LinkKind{}
	for _, link := range added.Links {
		kinds[filepath.Base(link.Path)] = link.Kind
	}
	if kinds["rules"] != LinkJunction || kinds["settings.json"] != LinkCopy || len(junctions) != 1 {
		t.Errorf("kinds = %v, junctions %v", kinds, junctions)
	}
	if len(added.Warnings) != 2 || !strings.Contains(added.Warnings[0], "not shared") {
		t.Errorf("warnings = %q", added.Warnings)
	}
	if content, _ := b.read(".claude-work/settings.json"); content != `{"theme":"dark"}` {
		t.Errorf("copy = %q", content)
	}
}

func TestAdoptAndRename(t *testing.T) {
	b := newBed(t, "linux")
	b.write("old-claude/.claude.json", `{"oauthAccount":{"emailAddress":"me@corp.test"}}`)
	added, err := b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "corp", Adopt: b.path("old-claude")})
	if err != nil || !added.Account.Adopted || added.Account.Dir != b.path("old-claude") {
		t.Fatalf("adopt = %+v, %v", added, err)
	}
	if entries, _ := os.ReadDir(b.path("old-claude")); len(entries) != 1 {
		t.Errorf("adopt changed the directory: %v", entries)
	}
	_, err = b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "x", Adopt: b.path(".claude")})
	if err == nil {
		t.Error("adopting a missing directory succeeded")
	}
	if err := os.MkdirAll(b.path(".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "x", Adopt: b.path(".claude")})
	shaped(t, err, "default account", "ax account rename claude default x")

	renamed, err := b.m.Rename("claude", "CORP", "Corporate")
	if err != nil || renamed.ID != "corp" || renamed.Nickname != "Corporate" || renamed.Dir != b.path("old-claude") {
		t.Fatalf("rename = %+v, %v", renamed, err)
	}
	if _, err := b.m.Rename("claude", "default", "personal"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.m.Rename("claude", "personal", "corporate"); err == nil {
		t.Error("renaming onto another account's name succeeded")
	}
	_, err = b.m.Rename("claude", "corprate", "x")
	shaped(t, err, `unknown Claude Code account "corprate"`, "ax account use claude Corporate")
	listed, err := b.m.List("claude")
	if err != nil || len(listed) != 2 || listed[0].Nickname != "personal" || listed[1].Label != "me@corp.test" {
		t.Errorf("list = %+v, %v", listed, err)
	}
}

func TestRemovePreviewsThenApplies(t *testing.T) {
	b := newBed(t, "darwin")
	claudeDefaults(t, b)
	b.add("claude", "work")
	b.write(".claude-work/history.jsonl", "0123456789")
	workKey := Location{Key: keyOf(b, "claude", b.path(".claude-work"))}
	b.store.entries[workKey.Key] = []byte("work-login")
	ctx := context.Background()
	if _, err := b.m.Use(ctx, "claude", "work", ScopeProject); err != nil {
		t.Fatal(err)
	}
	if _, err := b.m.Use(ctx, "claude", "work", ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	preview, err := b.m.Remove(ctx, RemoveRequest{Harness: "claude", Name: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Applied || len(preview.Paths) != 1 || preview.Paths[0].Path != b.path(".claude-work") || preview.Paths[0].Bytes != 10 {
		t.Errorf("preview paths = %+v", preview.Paths)
	}
	if len(preview.Logins) != 1 || !strings.Contains(preview.Logins[0], "Claude Code-credentials-") || len(preview.Choices) != 2 {
		t.Errorf("preview = %+v", preview)
	}
	if _, err := os.Stat(b.path(".claude-work")); err != nil {
		t.Fatal("the preview deleted something")
	}
	noSecret(t, "work-login", preview)

	applied, err := b.m.Remove(ctx, RemoveRequest{Harness: "claude", Name: "work", Apply: true})
	if err != nil || !applied.Applied {
		t.Fatalf("apply = %+v, %v", applied, err)
	}
	if _, err := os.Stat(b.path(".claude-work")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the account directory is still there")
	}
	for _, rel := range []string{".claude/settings.json", ".claude/rules/go.md", "dotfiles/CLAUDE.md"} {
		if _, ok := b.read(rel); !ok {
			t.Errorf("removing the account deleted the shared %s", rel)
		}
	}
	if _, ok := b.store.entries[workKey.Key]; ok {
		t.Error("the account's keychain login is still there")
	}
	if r := b.registry(); len(r.Accounts) != 0 || len(r.Current) != 0 || len(r.Projects) != 0 {
		t.Errorf("registry = %+v", r)
	}
	if _, ok, _ := b.m.Receipt("claude", "work"); ok {
		t.Error("the receipt is still there")
	}
}

func TestRemoveKeepsWhatIsNotAxs(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	b.write("mine/.claude.json", "{}")
	if _, err := b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "mine", Adopt: b.path("mine")}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		keep bool
		dir  string
	}{{"work", true, ".claude-work"}, {"mine", false, "mine"}} {
		removal, err := b.m.Remove(context.Background(), RemoveRequest{Harness: "claude", Name: test.name, KeepDir: test.keep, Apply: true})
		if err != nil || len(removal.Paths) != 0 || len(removal.Kept) != 1 {
			t.Errorf("remove %s = %+v, %v", test.name, removal, err)
		}
		if _, err := os.Stat(b.path(test.dir)); err != nil {
			t.Errorf("%s was deleted", test.dir)
		}
	}
	_, err := b.m.Remove(context.Background(), RemoveRequest{Harness: "claude", Name: "default"})
	shaped(t, err, "cannot remove the default Claude Code account", "ax account logout claude default")
}

func TestRegistryUpdatesDoNotLoseEachOther(t *testing.T) {
	b := newBed(t, "linux")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a' + i))
			if err := b.m.update(func(r *Registry) error { r.put(Account{Harness: "pi", ID: name, Nickname: name}); return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := len(b.registry().Accounts); got != 8 {
		t.Errorf("accounts = %d, want 8", got)
	}
	if err := os.WriteFile(b.m.registryFile(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := b.m.List("")
	shaped(t, err, "cannot read the account registry", "fix or delete")
}

func TestUsageDirs(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	b.add("codex", "side")
	registered, err := b.m.UsageAccounts()
	dirs := map[string][]string{}
	for _, a := range registered {
		if !a.Default() {
			dirs[a.Harness] = append(dirs[a.Harness], a.Dir)
		}
	}
	if err != nil || len(dirs["claude"]) != 1 || dirs["claude"][0] != b.path(".claude-work") || dirs["codex"][0] != b.path(".codex-side") {
		t.Errorf("UsageDirs = %v, %v", dirs, err)
	}
}

func keyOf(b *bed, harness, dir string) secret.Key {
	a, _ := Lookup(harness)
	loc, err := a.Live(b.m.Machine(), dir)
	if err != nil {
		b.t.Fatal(err)
	}
	return loc.Key
}

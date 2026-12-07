package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountRenameKeepsTheDirectoryAndMovesTheLauncher(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	out := b.must("account", "rename", "work", "office")
	if !strings.Contains(out, "work is now called office; its directory and login are unchanged") {
		t.Errorf("rename:\n%s", out)
	}
	shims := filepath.Join(os.Getenv("AX_STATE_DIR"), "shims")
	if _, err := os.Lstat(filepath.Join(shims, "claude-office")); err != nil {
		t.Errorf("no launcher for the new name: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(shims, "claude-work")); err == nil {
		t.Error("the launcher for the old name is still there")
	}
	if _, err := os.Stat(b.path(".claude-work")); err != nil {
		t.Errorf("rename moved the directory: %v", err)
	}
	b.must("account", "add", "home", "--no-login")
	wantFailure(t, b.fails("account", "rename", "office", "home"), `cannot add "home"`, "ax account list claude")
}

func TestAccountRemovePreviewsFirstThenDeletes(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	b.write(b.path(".claude-work/history.jsonl"), strings.Repeat("x", 2048))
	b.must("account", "use", "work")

	preview := b.must("account", "remove", "work")
	for _, want := range []string{"would change this; nothing was changed", "delete", b.path(".claude-work"), "KB", "forget  ", "the global choice of Claude Code account",
		"This cannot be undone", "hint: ax account remove claude work --apply"} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview lacks %q:\n%s", want, preview)
		}
	}
	if _, err := os.Stat(b.path(".claude-work")); err != nil {
		t.Fatalf("the preview deleted the directory: %v", err)
	}

	kept := b.must("account", "remove", "work", "--keep-dir")
	if !strings.Contains(kept, "keep") || !strings.Contains(kept, "Nothing is deleted from disk") {
		t.Errorf("--keep-dir preview:\n%s", kept)
	}

	applied := b.must("account", "remove", "work", "--apply")
	if !strings.Contains(applied, "removed work (Claude Code)") {
		t.Errorf("apply:\n%s", applied)
	}
	if _, err := os.Stat(b.path(".claude-work")); !os.IsNotExist(err) {
		t.Errorf("the account directory is still there: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(os.Getenv("AX_STATE_DIR"), "shims", "claude-work")); !os.IsNotExist(err) {
		t.Errorf("the launcher outlived its account: %v", err)
	}
	wantFailure(t, b.fails("account", "remove", "default"), "cannot remove the default Claude Code account", "ax account logout claude default")
}

func TestAccountRemovePreviewNamesSecureStoreEntriesAndNeverReadsThemOut(t *testing.T) {
	b := newAccountBed(t)
	b.agySignIn(sentinel + "-default")
	b.must("account", "add", "agy", "personal", "--no-login")
	b.agySignIn(sentinel + "-personal")
	b.must("account", "add", "agy", "second", "--no-login")

	preview := b.must("account", "remove", "agy", "personal")
	if !strings.Contains(preview, "secure store entry ax-account / agy/personal") || strings.Contains(preview, "SENTINEL") {
		t.Errorf("a login must be named, never shown:\n%s", preview)
	}
	if !strings.Contains(preview, "This cannot be undone") {
		t.Errorf("deleting a login must say it cannot be undone:\n%s", preview)
	}
}

func TestAccountLoginAndLogoutRunTheHarnessCommands(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	out := b.must("account", "login", "work")
	if !strings.Contains(out, "work is signed in as me@example.com") || len(b.signIns) != 1 {
		t.Errorf("login:\n%s (%d sign-ins)", out, len(b.signIns))
	}

	if out = b.must("account", "logout", "claude", "work"); len(b.signIns) != 2 || !strings.HasSuffix(strings.Join(b.signIns[1].argv, " "), "auth logout") {
		t.Errorf("logout ran %q:\n%s", b.signIns[1].argv, out)
	}

	b.must("account", "login", "default")
	last := b.signIns[len(b.signIns)-1]
	if got := envEntry(last.env, "CLAUDE_CONFIG_DIR"); got != "CLAUDE_CONFIG_DIR=" && got != "CLAUDE_CONFIG_DIR unset" {
		t.Errorf("the default account signed in with %s", got)
	}
	wantFailure(t, b.fails("account", "login", "agy", "default"), "cannot sign in to default", "")
}

func TestAccountRemoveHintKeepsRequestedDirectory(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	path := b.path(".claude-work/history.jsonl")
	b.write(path, "retained")
	preview := b.must("account", "remove", "work", "--keep-dir")
	_, command, ok := strings.Cut(preview, "hint: ax ")
	if !ok {
		t.Fatal(preview)
	}
	line, _, _ := strings.Cut(command, "\n")
	b.must(strings.Fields(line)...)
	if data, err := os.ReadFile(path); err != nil || string(data) != "retained" {
		t.Fatalf("history after printed command: %q, %v", data, err)
	}
}

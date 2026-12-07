package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/secret"
)

// memoryStore is a secure store in a map, so no account test reaches the
// real keychain.
type memoryStore struct {
	mu      sync.Mutex
	entries map[secret.Key][]byte
}

func (s *memoryStore) Get(_ context.Context, k secret.Key) (secret.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.entries[k]
	if !ok {
		return secret.Secret{}, secret.ErrNotFound
	}
	return secret.New(value), nil
}

func (s *memoryStore) Put(_ context.Context, k secret.Key, v secret.Secret, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[k] = v.Bytes()
	return nil
}

func (s *memoryStore) Delete(_ context.Context, k secret.Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, k)
	return nil
}

// signInCall is one harness sign-in or sign-out command that ran.
type signInCall struct {
	argv []string
	env  []string
}

// execCall is one harness start that replaced the process.
type execCall struct {
	binary string
	argv   []string
	env    []string
}

// accountBed replaces everything an account command reaches outside the
// process: the secure store, the process list, the sign-in commands, the
// replacement of the process and the skill installer.
type accountBed struct {
	t        *testing.T
	call     func(args ...string) (string, error)
	home     string
	bin      string // where the fake harness programs are
	exe      string // the fake ax program the launchers link to
	store    *memoryStore
	running  map[string]bool
	signIns  []signInCall
	signErr  error
	execs    []execCall
	skills   []string
	skillErr error
	// skillSkipped are the files the fake skill install leaves out.
	skillSkipped []string
	email        string // who the fake sign-in signs in as
}

func newAccountBed(t *testing.T) *accountBed {
	t.Helper()
	call := testCLI(t)
	b := &accountBed{t: t, call: call, home: os.Getenv("HOME"), store: &memoryStore{entries: map[secret.Key][]byte{}},
		running: map[string]bool{}, email: "me@example.com"}
	b.bin = filepath.Join(t.TempDir(), "bin")
	b.exe = b.program(filepath.Join(t.TempDir(), "axdir"), "ax")
	for _, name := range []string{"claude", "codex", "pi", "agy"} {
		b.program(b.bin, name)
	}
	t.Setenv("PATH", b.bin)
	t.Setenv("SHELL", "/bin/zsh")
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(name, "") // isolate points them at a directory; a test that wants one set sets it
	}
	oldOptions, oldSignIn, oldExec, oldInstalling, oldExecutable := accountOptions, accountSignIn, accountExec, accountInstalling, accountExecutable
	t.Cleanup(func() {
		accountOptions, accountSignIn, accountExec, accountInstalling, accountExecutable = oldOptions, oldSignIn, oldExec, oldInstalling, oldExecutable
	})
	accountOptions = func() login.Options {
		return login.Options{GOOS: "linux", User: "tester", Store: b.store, Run: b.processes,
			Lookup: func(name string) (string, bool) { value := os.Getenv(name); return value, value != "" }}
	}
	accountSignIn = b.signIn
	accountExec = func(binary string, argv, env []string) error {
		b.execs = append(b.execs, execCall{binary, argv, env})
		return nil
	}
	accountInstalling = func(harness, dir string) ([]string, error) {
		b.skills = append(b.skills, dir)
		return b.skillSkipped, b.skillErr
	}
	accountExecutable = func() string { return b.exe }
	return b
}

func (b *accountBed) program(dir, name string) string {
	b.t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		b.t.Fatal(err)
	}
	return path
}

// processes answers the process list the way pgrep would.
func (b *accountBed) processes(_ context.Context, argv []string) ([]byte, error) {
	if b.running[argv[len(argv)-1]] {
		return []byte("4242\n"), nil
	}
	return nil, nil
}

// signIn is the harness sign-in command: it records itself and, when it
// signs in, writes the account record the harness would write.
func (b *accountBed) signIn(_ context.Context, argv, env []string) error {
	b.signIns = append(b.signIns, signInCall{argv, env})
	if b.signErr != nil {
		return b.signErr
	}
	for _, entry := range env {
		if dir, ok := strings.CutPrefix(entry, "CLAUDE_CONFIG_DIR="); ok && dir != "" && argv[len(argv)-1] == "login" {
			if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(sentinel+"-fake-login"), 0o600); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"`+b.email+`"}}`), 0o600)
		}
	}
	return nil
}

func (b *accountBed) path(rel string) string { return filepath.Join(b.home, filepath.FromSlash(rel)) }

func (b *accountBed) write(path, content string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// must runs a command that has to succeed and returns its output.
func (b *accountBed) must(args ...string) string {
	b.t.Helper()
	out, err := b.call(args...)
	if err != nil {
		b.t.Fatalf("ax %s: %v", strings.Join(args, " "), failure.Lines(err))
	}
	return out
}

// fails runs a command that has to fail and returns its error lines.
func (b *accountBed) fails(args ...string) []string {
	b.t.Helper()
	out, err := b.call(args...)
	if err == nil {
		b.t.Fatalf("ax %s succeeded, wrote %q", strings.Join(args, " "), out)
	}
	return failure.Lines(err)
}

// wantFailure checks the R14 shape: a first line holding what, and a hint
// line holding hint (any hint when hint is empty is not checked).
func wantFailure(t *testing.T, lines []string, what, hint string) {
	t.Helper()
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "ax: ") || !strings.Contains(lines[0], what) {
		t.Errorf("first line = %q, want it to hold %q", lines, what)
		return
	}
	if hint != "" && (len(lines) < 2 || !strings.HasPrefix(lines[1], "hint: ") || !strings.Contains(lines[1], hint)) {
		t.Errorf("lines = %q, want a hint holding %q", lines, hint)
	}
}

// envEntry is the value of one variable in an environment, for messages that
// must not print the rest of it.
func envEntry(env []string, name string) string {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return name + "=" + value
		}
	}
	return name + " unset"
}

package secret

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"agenttricks/internal/failure"
)

func TestSecretIsRedactedEverywhere(t *testing.T) {
	s := New([]byte(sentinel))
	holder := struct {
		Token Secret
		Ptr   *Secret
	}{s, &s}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10.3v"} {
		if got := fmt.Sprintf(verb, s); got != redacted {
			t.Errorf("%s = %q", verb, got)
		}
		if got := fmt.Sprintf(verb, holder); strings.Contains(got, "SENTINEL") {
			t.Errorf("%s of a struct = %q", verb, got)
		}
	}
	data, err := json.Marshal(holder)
	if err != nil || strings.Contains(string(data), "SENTINEL") || !strings.Contains(string(data), `"[redacted]"`) {
		t.Errorf("json = %s, %v", data, err)
	}
	text, err := s.MarshalText()
	if err != nil || string(text) != redacted {
		t.Errorf("text = %s, %v", text, err)
	}
	if string(s.Bytes()) != sentinel {
		t.Error("Bytes does not return the secret")
	}
}

func TestSecretCopiesAndWipes(t *testing.T) {
	source := []byte("abc")
	s := New(source)
	source[0] = 'x'
	out := s.Bytes()
	out[1] = 'y'
	if string(s.Bytes()) != "abc" {
		t.Errorf("secret shares memory with its caller: %q", s.Bytes())
	}
	if !s.Equal(New([]byte("abc"))) || s.Equal(New([]byte("abd"))) || s.Equal(New([]byte("ab"))) {
		t.Error("Equal is wrong")
	}
	s.Wipe()
	if string(s.Bytes()) != "\x00\x00\x00" {
		t.Errorf("Wipe left %q", s.Bytes())
	}
}

func TestKeyRefusesLineBreaks(t *testing.T) {
	store := keychain{run: (&recorder{t: t}).run}
	for _, key := range []Key{{"", "a"}, {"s", ""}, {"s\nadd-generic-password", "a"}, {"s", "a\r"}, {"s", "a\x00"}} {
		if err := store.Put(context.Background(), key, New([]byte("x")), "l"); err == nil {
			t.Errorf("Put(%q) succeeded", key)
		}
	}
	if err := store.Put(context.Background(), Key{"s", "a"}, New([]byte("x")), "two\nlines"); err == nil {
		t.Error("a label with a line break was accepted")
	}
}

func TestKeychainCommands(t *testing.T) {
	ctx := context.Background()
	key := Key{"Claude Code-credentials", "me"}
	rec := &recorder{t: t, reply: func(argv []string, _ []byte) ([]byte, error) {
		if argv[1] == "find-generic-password" {
			return []byte(sentinel + "\n"), nil
		}
		return nil, nil
	}}
	store := keychain{run: rec.run}
	got, err := store.Get(ctx, key)
	if err != nil || string(got.Bytes()) != sentinel {
		t.Fatalf("Get = %q, %v", got.Bytes(), err)
	}
	if err := store.Put(ctx, key, New([]byte(sentinel)), `ax "parked" login`); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"security find-generic-password -s Claude Code-credentials -a me -w",
		"security -i",
		"security delete-generic-password -s Claude Code-credentials -a me",
	}
	for i, c := range rec.calls {
		if strings.Join(c.argv, " ") != want[i] {
			t.Errorf("call %d = %q, want %q", i, c.argv, want[i])
		}
	}
	line := string(rec.calls[1].stdin)
	wantLine := `add-generic-password -U -s "Claude Code-credentials" -a "me" -l "ax \"parked\" login" -X ` + hex.EncodeToString([]byte(sentinel)) + "\n"
	if line != wantLine {
		t.Errorf("stdin = %q\nwant    %q", line, wantLine)
	}
}

// security -i splits a line past its buffer into two commands, which would
// store part of the secret; such a write is refused before anything runs.
func TestKeychainRefusesWhatOneLineCannotCarry(t *testing.T) {
	rec := &recorder{t: t}
	store := keychain{run: rec.run}
	key := Key{"ax-account", "codex/default"}
	prefix := len(`add-generic-password -U -s "ax-account" -a "codex/default" -l "l" -X `)
	fits := (interactiveLine - prefix - 1) / 2
	if err := store.Put(context.Background(), key, New(make([]byte, fits)), "l"); err != nil {
		t.Fatalf("a secret that fits was refused: %v", err)
	}
	if line := rec.calls[0].stdin; len(line) > interactiveLine {
		t.Errorf("line is %d bytes, over %d", len(line), interactiveLine)
	}
	err := store.Put(context.Background(), key, New([]byte(strings.Repeat(sentinel, 100))), "l")
	assertShaped(t, err, "account directory")
	noLeak(t, err)
	if len(rec.calls) != 1 {
		t.Error("an oversized secret reached security")
	}
}

func TestKeychainFailures(t *testing.T) {
	ctx := context.Background()
	key := Key{"svc", "acct"}
	tests := []struct {
		name     string
		err      error
		get      error // nil: a shaped failure is expected
		deleteOK bool
		hint     string
	}{
		{"missing entry", exitError(t, keychainNotFound, "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain."), ErrNotFound, true, ""},
		{"locked", exitError(t, keychainLocked, "User interaction is not allowed."), nil, false, "security unlock-keychain"},
		{"denied", exitError(t, keychainCancelled, ""), nil, false, "choose Allow"},
		{"no tool", &exec.Error{Name: "security", Err: exec.ErrNotFound}, nil, false, "install security"},
		{"timeout", context.DeadlineExceeded, nil, false, "answer any dialog"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := &recorder{t: t, reply: func([]string, []byte) ([]byte, error) { return []byte(sentinel), test.err }}
			store := keychain{run: rec.run}
			_, err := store.Get(ctx, key)
			noLeak(t, err)
			if test.get != nil {
				if !errors.Is(err, test.get) {
					t.Errorf("Get error = %v, want %v", err, test.get)
				}
			} else {
				assertShaped(t, err, test.hint)
			}
			deleteErr := store.Delete(ctx, key)
			if test.deleteOK != (deleteErr == nil) {
				t.Errorf("Delete error = %v", deleteErr)
			}
			putErr := store.Put(ctx, key, New([]byte(sentinel)), "l")
			noLeak(t, putErr)
			if putErr == nil {
				t.Error("Put succeeded on a failing command")
			}
		})
	}
}

// assertShaped checks the R14 shape: a cause after the colon and the hint.
func assertShaped(t *testing.T, err error, hint string) {
	t.Helper()
	var e *failure.Error
	if !errors.As(err, &e) {
		t.Fatalf("error %v (%T) is not a failure.Error", err, err)
	}
	if !strings.HasPrefix(e.What, "cannot ") || e.Why == "" {
		t.Errorf("shape = %q / %q", e.What, e.Why)
	}
	if hint != "" && !strings.Contains(e.Hint, hint) {
		t.Errorf("hint = %q, want it to contain %q", e.Hint, hint)
	}
	lines := failure.Lines(err)
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "ax: cannot ") {
		t.Errorf("lines = %q", lines)
	}
}

func TestSecretServiceCommands(t *testing.T) {
	ctx := context.Background()
	key := Key{"gemini", "antigravity"}
	rec := &recorder{t: t, reply: func(argv []string, _ []byte) ([]byte, error) {
		if argv[1] == "lookup" {
			return []byte(sentinel), nil
		}
		return nil, nil
	}}
	store := secretService{run: rec.run}
	got, err := store.Get(ctx, key)
	if err != nil || string(got.Bytes()) != sentinel {
		t.Fatalf("Get = %q, %v", got.Bytes(), err)
	}
	if err := store.Put(ctx, key, New([]byte(sentinel)), "ax login"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"secret-tool lookup service gemini username antigravity",
		"secret-tool store --label=ax login service gemini username antigravity",
		"secret-tool clear service gemini username antigravity",
	}
	for i, c := range rec.calls {
		if strings.Join(c.argv, " ") != want[i] {
			t.Errorf("call %d = %q, want %q", i, c.argv, want[i])
		}
	}
	if string(rec.calls[1].stdin) != sentinel {
		t.Errorf("store stdin = %q", rec.calls[1].stdin)
	}
}

func TestSecretServiceFailures(t *testing.T) {
	ctx := context.Background()
	key := Key{"gemini", "antigravity"}
	tests := []struct {
		name     string
		err      error
		notFound bool
		hint     string
	}{
		{"missing entry", exitError(t, 1, ""), true, ""},
		{"no service", exitError(t, 1, "secret-tool: Cannot autolaunch D-Bus without X11 $DISPLAY"), false, "GNOME Keyring"},
		{"no collection", exitError(t, 1, "The name org.freedesktop.secrets was not provided by any .service files"), false, "KeePassXC"},
		{"no tool", &exec.Error{Name: "secret-tool", Err: exec.ErrNotFound}, false, "libsecret-tools"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := &recorder{t: t, reply: func([]string, []byte) ([]byte, error) { return []byte(sentinel), test.err }}
			store := secretService{run: rec.run}
			_, err := store.Get(ctx, key)
			noLeak(t, err)
			if test.notFound {
				if !errors.Is(err, ErrNotFound) {
					t.Errorf("Get error = %v", err)
				}
				if err := store.Delete(ctx, key); err != nil {
					t.Errorf("Delete of a missing entry = %v", err)
				}
				return
			}
			assertShaped(t, err, test.hint)
			putErr := store.Put(ctx, key, New([]byte(sentinel)), "l")
			noLeak(t, putErr)
			assertShaped(t, putErr, test.hint)
		})
	}
}

func TestSystemOnThisPlatform(t *testing.T) {
	store, err := System(func(context.Context, []string, []byte) ([]byte, error) {
		t.Error("System ran a command")
		return nil, nil
	})
	if err != nil {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("System error = %v, want one wrapping errors.ErrUnsupported", err)
		}
		return
	}
	if store == nil {
		t.Fatal("System returned no store")
	}
}

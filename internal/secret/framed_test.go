package secret

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fakeKeychain answers security(1) the way macOS does: -w prints a value
// with a non-printable byte as hex, -i takes one command a line of at most
// interactiveLine bytes, and a missing entry exits with status 44.
type fakeKeychain struct {
	t        *testing.T
	entries  map[Key][]byte
	notFound error
}

func newFakeKeychain(t *testing.T) (*fakeKeychain, *recorder) {
	f := &fakeKeychain{t: t, entries: map[Key][]byte{}, notFound: exitError(t, keychainNotFound, "")}
	return f, &recorder{t: t, reply: f.reply}
}

func (f *fakeKeychain) reply(argv []string, stdin []byte) ([]byte, error) {
	if argv[0] == "osascript" {
		var parts []int
		for key := range f.entries {
			suffix, ok := strings.CutPrefix(key.Account, argv[7]+"#")
			if key.Service == argv[6] && ok {
				if i, err := strconv.Atoi(suffix); err == nil {
					parts = append(parts, i)
				}
			}
		}
		return json.Marshal(parts)
	}
	switch argv[1] {
	case "find-generic-password":
		value, ok := f.entries[Key{argv[3], argv[5]}]
		if !ok {
			return nil, f.notFound
		}
		if slices.ContainsFunc([]byte(value), func(b byte) bool { return b < 0x20 || b >= 0x7f }) {
			return []byte(hex.EncodeToString(value) + "\n"), nil
		}
		return append(bytes.Clone(value), '\n'), nil
	case "delete-generic-password":
		key := Key{argv[3], argv[5]}
		if _, ok := f.entries[key]; !ok {
			return nil, f.notFound
		}
		delete(f.entries, key)
		return nil, nil
	}
	if len(stdin) > interactiveLine {
		f.t.Errorf("a line of %d bytes would be cut", len(stdin))
	}
	words := shellWords(strings.TrimSuffix(string(stdin), "\n"))
	value, err := hex.DecodeString(words[len(words)-1])
	if err != nil {
		f.t.Fatalf("stdin %q: %v", stdin, err)
	}
	f.entries[Key{words[3], words[5]}] = value
	return nil, nil
}

// shellWords splits security's interactive syntax: double quotes group, a
// backslash escapes.
func shellWords(line string) []string {
	var words []string
	var word strings.Builder
	quoted, escaped := false, false
	for _, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ' ' && !quoted:
			words = append(words, word.String())
			word.Reset()
		default:
			word.WriteRune(r)
		}
	}
	return append(words, word.String())
}

// codexLogin is an auth.json the size Codex writes, with newlines.
func codexLogin(size int) []byte {
	var b strings.Builder
	b.WriteString("{\n  \"tokens\": {\n    \"id_token\": \"" + sentinel)
	for b.Len() < size-8 {
		b.WriteString("abcdefghij")
	}
	b.WriteString("\"\n  }\n}\n")
	return []byte(b.String())
}

func TestFramedStoreCarriesOwnEntriesWhole(t *testing.T) {
	ctx := context.Background()
	key := Key{OwnService, "codex/default"}
	for _, size := range []int{40, 1100, 1200, 5000, 9000} {
		fake, rec := newFakeKeychain(t)
		store := framed{raw: keychain{run: rec.run}}
		login := codexLogin(size)
		if err := store.Put(ctx, key, New(login), "ax: parked codex login of default"); err != nil {
			t.Fatalf("%d bytes: put: %v", size, err)
		}
		got, err := store.Get(ctx, key)
		if err != nil || !bytes.Equal(got.Bytes(), login) {
			t.Fatalf("%d bytes: get = %d bytes, %v", size, got.Len(), err)
		}
		for k, v := range fake.entries {
			if bytes.Contains(v, []byte(sentinel)) || bytes.ContainsAny(v, "\n") {
				t.Errorf("%d bytes: %s is stored raw", size, k)
			}
		}
		if err := store.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		if len(fake.entries) != 0 {
			t.Errorf("%d bytes: delete left %d entries", size, len(fake.entries))
		}
	}
}

func TestFramedStoreDropsPartsAShorterValueNoLongerNeeds(t *testing.T) {
	ctx := context.Background()
	key := Key{OwnService, "claude/work"}
	fake, rec := newFakeKeychain(t)
	store := framed{raw: keychain{run: rec.run}}
	if err := store.Put(ctx, key, New(codexLogin(6000)), "l"); err != nil {
		t.Fatal(err)
	}
	parts := len(fake.entries) - 1
	if parts < 4 {
		t.Fatalf("a 6000-byte login is in %d parts", parts)
	}
	// A part an interrupted write left beyond what any header counts.
	fake.entries[partKey(key, parts+1)] = []byte("stray")
	if err := store.Put(ctx, key, New([]byte("short")), "l"); err != nil {
		t.Fatal(err)
	}
	if len(fake.entries) != 1 {
		t.Errorf("entries after a short write = %d, want the one", len(fake.entries))
	}
	if got, err := store.Get(ctx, key); err != nil || string(got.Bytes()) != "short" {
		t.Errorf("get = %q, %v", got.Bytes(), err)
	}
}

func TestLegacyFramedDeleteWithMissingHeaderAndPrefix(t *testing.T) {
	fake, rec := newFakeKeychain(t)
	key := Key{OwnService, "codex/work"}
	for _, i := range []int{2, 3, 9999} {
		fake.entries[partKey(key, i)] = []byte("fragment")
	}
	other := partKey(Key{OwnService, "codex/other"}, 2)
	fake.entries[other] = []byte("keep")
	if err := (framed{raw: keychain{run: rec.run}}).Delete(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if len(fake.entries) != 1 || string(fake.entries[other]) != "keep" {
		t.Errorf("remaining entries %d", len(fake.entries))
	}
}

func TestFramedDeleteRetries(t *testing.T) {
	ctx := context.Background()
	key := Key{OwnService, "codex/work"}
	fake, rec := newFakeKeychain(t)
	store := framed{raw: keychain{run: rec.run}}
	if err := store.Put(ctx, key, New(codexLogin(6000)), "l"); err != nil {
		t.Fatal(err)
	}
	failed := false
	rec.reply = func(argv []string, stdin []byte) ([]byte, error) {
		if argv[1] == "delete-generic-password" && argv[5] == partKey(key, 2).Account && !failed {
			failed = true
			return nil, errors.New("interrupted")
		}
		return fake.reply(argv, stdin)
	}
	if err := store.Delete(ctx, key); err == nil {
		t.Fatal("expected interrupted deletion")
	}
	if err := store.Delete(ctx, key); err != nil || len(fake.entries) != 0 {
		t.Errorf("retry left %d entries: %v", len(fake.entries), err)
	}
}

func TestFramedStoreRefusesDamagedParts(t *testing.T) {
	ctx := context.Background()
	key := Key{OwnService, "codex/work"}
	for _, damage := range []string{"changed", "missing"} {
		fake, rec := newFakeKeychain(t)
		store := framed{raw: keychain{run: rec.run}}
		if err := store.Put(ctx, key, New(codexLogin(4000)), "l"); err != nil {
			t.Fatal(err)
		}
		if damage == "missing" {
			delete(fake.entries, partKey(key, 2))
		} else {
			fake.entries[partKey(key, 2)][0] ^= 1
		}
		_, err := store.Get(ctx, key)
		assertShaped(t, err, "ax account status")
		noLeak(t, err)
	}
}

// Entries of a harness keep the harness's format; only the hex read-back of
// -w is undone.
func TestFramedStoreLeavesHarnessEntriesAlone(t *testing.T) {
	ctx := context.Background()
	key := Key{"Claude Code-credentials", "me"}
	fake, rec := newFakeKeychain(t)
	store := framed{raw: keychain{run: rec.run}}
	login := []byte("{\"claudeAiOauth\":\n\"" + sentinel + "\"}")
	if err := store.Put(ctx, key, New(login), "Claude Code-credentials"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fake.entries[key], login) {
		t.Errorf("stored %q, want the login as it is", fake.entries[key])
	}
	got, err := store.Get(ctx, key)
	if err != nil || !bytes.Equal(got.Bytes(), login) {
		t.Errorf("get = %q, %v", got.Bytes(), err)
	}
}

func TestKeychainDecodesHexReadBack(t *testing.T) {
	tests := []struct {
		name, printed, want string
	}{
		{"a newline", hex.EncodeToString([]byte("{\n}")) + "\n", "{\n}"},
		{"UTF-8", hex.EncodeToString([]byte("café")) + "\n", "café"},
		{"upper-case hex", strings.ToUpper(hex.EncodeToString([]byte("a\tb"))) + "\n", "a\tb"},
		{"a printable password of hex digits", "41424344\n", "41424344"},
		{"odd length", "abc\n", "abc"},
		{"plain text", "token\n", "token"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rec := &recorder{t: t, reply: func([]string, []byte) ([]byte, error) { return []byte(test.printed), nil }}
			got, err := keychain{run: rec.run}.Get(context.Background(), Key{"svc", "acct"})
			if err != nil || string(got.Bytes()) != test.want {
				t.Errorf("get = %q, %v; want %q", got.Bytes(), err, test.want)
			}
		})
	}
}

func TestFramedStoreReadsAnEntryWrittenBeforeFraming(t *testing.T) {
	fake, rec := newFakeKeychain(t)
	key := Key{OwnService, "agy/default"}
	fake.entries[key] = []byte("raw-login")
	got, err := framed{raw: keychain{run: rec.run}}.Get(context.Background(), key)
	if err != nil || string(got.Bytes()) != "raw-login" {
		t.Errorf("get = %q, %v", got.Bytes(), err)
	}
	if _, err := (framed{raw: keychain{run: rec.run}}).Get(context.Background(), Key{OwnService, "none"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing entry = %v, want ErrNotFound", err)
	}
}

package secret

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// storedCredential is what the fake Credential Manager keeps per target.
type storedCredential struct {
	user, comment string
	kind, persist uint32
	blob          []byte
}

// fakeCredentials stands in for advapi32 the way the real calls behave: a
// missing target is ERROR_NOT_FOUND and every read is freed.
type fakeCredentials struct {
	entries map[string]storedCredential
	fail    error
	reads   int
	frees   int
}

func (f *fakeCredentials) calls() credentialCalls {
	return credentialCalls{
		write: func(c *credential) error {
			if f.fail != nil {
				return f.fail
			}
			var blob []byte
			if c.CredentialBlob != nil {
				blob = bytes.Clone(unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize))
			}
			f.entries[utf16Text(c.TargetName)] = storedCredential{user: utf16Text(c.UserName), comment: utf16Text(c.Comment),
				kind: c.Type, persist: c.Persist, blob: blob}
			return nil
		},
		read: func(target *uint16) (*credential, error) {
			if f.fail != nil {
				return nil, f.fail
			}
			entry, ok := f.entries[utf16Text(target)]
			if !ok {
				return nil, credentialNotFound
			}
			f.reads++
			blob := bytes.Clone(entry.blob)
			c := &credential{Type: entry.kind, TargetName: target, CredentialBlobSize: uint32(len(blob))}
			if len(blob) > 0 {
				c.CredentialBlob = &blob[0]
			}
			return c, nil
		},
		free: func(*credential) { f.frees++ },
		delete: func(target *uint16) error {
			if f.fail != nil {
				return f.fail
			}
			if _, ok := f.entries[utf16Text(target)]; !ok {
				return credentialNotFound
			}
			delete(f.entries, utf16Text(target))
			return nil
		},
	}
}

// utf16Text decodes a NUL-terminated UTF-16 string.
func utf16Text(p *uint16) string {
	if p == nil {
		return ""
	}
	var units []uint16
	for at := unsafe.Pointer(p); *(*uint16)(at) != 0; at = unsafe.Add(at, 2) {
		units = append(units, *(*uint16)(at))
	}
	return string(utf16.Decode(units))
}

func TestCredentialManagerRoundTrip(t *testing.T) {
	ctx := context.Background()
	fake := &fakeCredentials{entries: map[string]storedCredential{}}
	store := credentialManager{calls: fake.calls()}
	key := Key{"gemini", "antigravity"}
	if _, err := store.Get(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get of a missing entry = %v", err)
	}
	if err := store.Put(ctx, key, New([]byte(sentinel)), "ax: parked login"); err != nil {
		t.Fatal(err)
	}
	entry, ok := fake.entries["gemini:antigravity"]
	if !ok {
		t.Fatalf("targets = %v, want gemini:antigravity", fake.entries)
	}
	if entry.user != "antigravity" || entry.kind != credentialGeneric || entry.persist != credentialLocalMachine || entry.comment != "ax: parked login" {
		t.Errorf("entry = %+v", entry)
	}
	got, err := store.Get(ctx, key)
	if err != nil || string(got.Bytes()) != sentinel {
		t.Fatalf("Get = %q, %v", got.Bytes(), err)
	}
	if fake.frees != fake.reads {
		t.Errorf("reads %d, frees %d: every read must be freed", fake.reads, fake.frees)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing entry = %v", err)
	}
}

func TestCredentialManagerEmptyAndLimit(t *testing.T) {
	ctx := context.Background()
	fake := &fakeCredentials{entries: map[string]storedCredential{}}
	store := credentialManager{calls: fake.calls()}
	key := Key{"ax-account", "codex/work"}
	if err := store.Put(ctx, key, New(nil), "empty"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, key); err != nil || !got.Empty() {
		t.Errorf("empty Get = %d bytes, %v", got.Len(), err)
	}
	if err := store.Put(ctx, key, New(bytes.Repeat([]byte("a"), credentialMaxBlob)), "max"); err != nil {
		t.Errorf("a blob at the limit was refused: %v", err)
	}
	err := store.Put(ctx, key, New(bytes.Repeat([]byte(sentinel), 100)), "big")
	assertShaped(t, err, "account directory")
	noLeak(t, err)
	if len(fake.entries[target(key)].blob) != credentialMaxBlob {
		t.Error("an over-limit write reached the Credential Manager")
	}
}

func TestCredentialManagerFailure(t *testing.T) {
	ctx := context.Background()
	fake := &fakeCredentials{entries: map[string]storedCredential{}, fail: syscall.Errno(5)}
	store := credentialManager{calls: fake.calls()}
	key := Key{"gemini", "antigravity"}
	for name, err := range map[string]error{
		"get":    func() error { _, err := store.Get(ctx, key); return err }(),
		"put":    store.Put(ctx, key, New([]byte(sentinel)), "l"),
		"delete": store.Delete(ctx, key),
	} {
		assertShaped(t, err, "")
		noLeak(t, err)
		if !strings.Contains(err.Error(), "Windows error 5") || !errors.Is(err, syscall.Errno(5)) {
			t.Errorf("%s error = %v", name, err)
		}
	}
}

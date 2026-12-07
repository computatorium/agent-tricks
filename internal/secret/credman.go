package secret

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"agenttricks/internal/failure"
)

// The Credential Manager constants of wincred.h.
const (
	credentialGeneric      = 1    // CRED_TYPE_GENERIC
	credentialLocalMachine = 2    // CRED_PERSIST_LOCAL_MACHINE
	credentialMaxBlob      = 2560 // CRED_MAX_CREDENTIAL_BLOB_SIZE: 5 × 512 bytes
	credentialNotFound     = syscall.Errno(1168)
)

type fileTime struct{ Low, High uint32 }

// credential is CREDENTIALW, field for field.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        fileTime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

// credentialCalls are advapi32's CredWriteW, CredReadW, CredFree and
// CredDeleteW. They are values so tests on any system can stand in for them.
type credentialCalls struct {
	write  func(c *credential) error
	read   func(target *uint16) (*credential, error)
	free   func(c *credential)
	delete func(target *uint16) error
}

// credentialManager is the Windows Credential Manager. Entries are generic
// credentials named "service:account", the form go-keyring uses, so an entry
// ax writes back is the one the harness looks up.
type credentialManager struct{ calls credentialCalls }

func target(key Key) string { return key.Service + ":" + key.Account }

func (m credentialManager) Get(_ context.Context, key Key) (Secret, error) {
	if err := key.validate(); err != nil {
		return Secret{}, err
	}
	name := utf16Pointer(target(key))
	c, err := m.calls.read(name)
	if errors.Is(err, credentialNotFound) {
		return Secret{}, ErrNotFound
	}
	if err != nil {
		return Secret{}, credentialFailure("read "+key.String()+" from the Windows Credential Manager", err)
	}
	defer m.calls.free(c)
	if c.CredentialBlobSize == 0 || c.CredentialBlob == nil {
		return Secret{}, nil
	}
	blob := unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)
	s := New(blob)
	clear(blob)
	return s, nil
}

func (m credentialManager) Put(_ context.Context, key Key, s Secret, label string) error {
	if err := key.validate(); err != nil {
		return err
	}
	if s.Len() > credentialMaxBlob {
		return failure.Newf("cannot write "+key.String()+" to the Windows Credential Manager",
			"the login is %d bytes and Windows keeps at most %d", s.Len(), credentialMaxBlob).
			WithHint("keep this login in its own account directory instead of switching it everywhere")
	}
	blob := s.Bytes()
	defer clear(blob)
	c := credential{
		Type:               credentialGeneric,
		TargetName:         utf16Pointer(target(key)),
		Comment:            utf16Pointer(label),
		CredentialBlobSize: uint32(len(blob)),
		Persist:            credentialLocalMachine,
		UserName:           utf16Pointer(key.Account),
	}
	if len(blob) > 0 {
		c.CredentialBlob = &blob[0]
	}
	if err := m.calls.write(&c); err != nil {
		return credentialFailure("write "+key.String()+" to the Windows Credential Manager", err)
	}
	return nil
}

func (m credentialManager) Delete(_ context.Context, key Key) error {
	if err := key.validate(); err != nil {
		return err
	}
	err := m.calls.delete(utf16Pointer(target(key)))
	if err == nil || errors.Is(err, credentialNotFound) {
		return nil
	}
	return credentialFailure("delete "+key.String()+" from the Windows Credential Manager", err)
}

func credentialFailure(doing string, err error) error {
	var errno syscall.Errno
	why := "the system refused"
	if errors.As(err, &errno) {
		why = fmt.Sprintf("Windows error %d", uint32(errno))
		if text := strings.TrimSpace(errno.Error()); text != "" {
			why += ": " + strings.TrimSuffix(text, ".")
		}
	}
	return failure.New("cannot "+doing, why).Wrapping(err)
}

// utf16Pointer encodes text as a NUL-terminated UTF-16 string. Key.validate
// has already refused a NUL inside it.
func utf16Pointer(text string) *uint16 {
	encoded := utf16.Encode([]rune(text + "\x00"))
	return &encoded[0]
}

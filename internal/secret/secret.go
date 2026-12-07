// Package secret keeps login material in the operating system's secure store:
// the macOS keychain, the Secret Service on Linux and the Windows Credential
// Manager (CLAUDE.md R13, R17). A secret never appears in a command's
// arguments, an error, a log or ax's own files, and prints as [redacted].
package secret

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/process"
)

// ErrNotFound is the error Get returns when the store has no such entry.
var ErrNotFound = errors.New("no such entry in the secure store")

// Key names one entry: a service and an account within it.
type Key struct{ Service, Account string }

// String names the entry for messages; it holds no secret.
func (k Key) String() string { return k.Service + " / " + k.Account }

// validate refuses names that the store's command protocols cannot carry
// safely: a line break would end a command early and start another.
func (k Key) validate() error {
	if k.Service == "" || k.Account == "" {
		return fmt.Errorf("secure store entry %q: service and account must both be set", k.String())
	}
	if strings.ContainsAny(k.Service+k.Account, "\x00\r\n") {
		return fmt.Errorf("secure store entry %q: names cannot hold line breaks", k.String())
	}
	return nil
}

// Secret is login material. Every way of printing or encoding it gives
// [redacted]; only Bytes reveals it.
type Secret struct{ b []byte }

const redacted = "[redacted]"

// New returns a Secret holding a copy of b.
func New(b []byte) Secret { return Secret{b: bytes.Clone(b)} }

// Bytes returns a copy of the secret's bytes.
func (s Secret) Bytes() []byte { return bytes.Clone(s.b) }

// Len is the secret's size in bytes.
func (s Secret) Len() int { return len(s.b) }

// Empty reports whether the secret holds nothing.
func (s Secret) Empty() bool { return len(s.b) == 0 }

// Equal reports whether two secrets hold the same bytes.
func (s Secret) Equal(other Secret) bool {
	return len(s.b) == len(other.b) && subtle.ConstantTimeCompare(s.b, other.b) == 1
}

// Wipe overwrites the secret's bytes so they do not linger in memory.
func (s Secret) Wipe() { clear(s.b) }

// String gives [redacted].
func (Secret) String() string { return redacted }

// GoString gives [redacted] for %#v.
func (Secret) GoString() string { return redacted }

// Format gives [redacted] for every verb and flag.
func (Secret) Format(state fmt.State, _ rune) {
	_, _ = state.Write([]byte(redacted)) // a fmt.State write cannot be reported anywhere
}

// MarshalJSON gives the JSON string "[redacted]".
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// MarshalText gives [redacted].
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// Store is an OS secure store.
type Store interface {
	// Get reads an entry; a missing one is ErrNotFound.
	Get(ctx context.Context, k Key) (Secret, error)
	// Put creates or replaces an entry. label is what the OS shows for it.
	Put(ctx context.Context, k Key, s Secret, label string) error
	// Delete removes an entry; a missing one is not an error.
	Delete(ctx context.Context, k Key) error
}

// Runner runs argv with stdin and returns its standard output. A secret
// travels only on stdin or stdout, never in argv.
type Runner func(ctx context.Context, argv []string, stdin []byte) ([]byte, error)

// deadline bounds one store command. The OS may ask the user to allow
// access, so it is long enough to answer a dialog.
const deadline = 2 * time.Minute

// Run is the Runner System uses when given none: the command runs through
// internal/process with a deadline.
func Run(ctx context.Context, argv []string, stdin []byte) ([]byte, error) {
	if len(argv) == 0 {
		return nil, errors.New("run command: no command given")
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	cmd := process.Command(ctx, argv[0], argv[1:]...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	return process.Output(ctx, cmd)
}

// commandFailure describes a failed store command using its exit status and
// the first line of stderr when available.
func commandFailure(doing, tool string, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return failure.MissingTool(doing, tool, installHint(tool)).Wrapping(err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return failure.New("cannot "+doing, tool+" did not answer in time").Wrapping(err).
			WithHint("answer any dialog the system shows, then run the command again")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		why := fmt.Sprintf("%s exited with status %d", tool, exit.ExitCode())
		if line := firstLine(exit.Stderr); line != "" {
			why += ": " + line
		}
		return failure.New("cannot "+doing, why).Wrapping(exit)
	}
	return failure.New("cannot "+doing, tool+" could not be started").Wrapping(err)
}

func firstLine(text []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(text)), "\n")
	return strings.TrimSpace(line)
}

func installHint(tool string) string {
	if tool == secretTool {
		return "install libsecret-tools (Debian, Ubuntu) or libsecret (Fedora, Arch)"
	}
	return "install " + tool + ", then run the command again"
}

// exitCode is the exit status of a failed command, or -1.
func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// stderrOf is the standard error a failed command left, or nil.
func stderrOf(err error) []byte {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.Stderr
	}
	return nil
}

package activity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Presence is what hooks know about one harness session. It is one small file
// per session, and the same file holds the time of the last prompt, which the
// stop hook turns into "how long the agent worked".
type Presence struct {
	Host      string    `json:"host"`
	Session   string    `json:"session"`
	Dir       string    `json:"dir,omitempty"`
	Model     string    `json:"model,omitempty"`
	State     LiveState `json:"state"`
	Since     time.Time `json:"since"`
	Prompt    time.Time `json:"prompt,omitempty"`
	Seen      time.Time `json:"seen"`
	Subagents int       `json:"subagents,omitempty"`
}

// presenceNameLength is the length of a presence file's name, 8 bytes in hex.
const presenceNameLength = 16

// Path is where a session's presence file lives under dir, or "" when the
// session is unknown and nothing can be kept.
func Path(dir, host, session string) string {
	if dir == "" || session == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(host + "\x00" + session))
	return filepath.Join(dir, hex.EncodeToString(sum[:presenceNameLength/2]))
}

// Load reads a session's presence. Files that earlier versions wrote hold a
// bare integer, the prompt time in nanoseconds; they load as a presence that
// has only a prompt time. ok is false when there is no usable file.
func Load(path string) (p Presence, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Presence{}, false
	}
	return parse(data)
}

func parse(data []byte) (Presence, bool) {
	if nanos, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil {
		return Presence{Prompt: time.Unix(0, nanos)}, true
	}
	var p Presence
	if json.Unmarshal(data, &p) != nil {
		return Presence{}, false
	}
	return p, true
}

// Mark lets update change a session's presence and writes it back in one
// atomic step. Mark stamps the session, the time it was seen, and the time the
// state began whenever update changed the state. The hook path calls it, so it
// is one read and one small write, with no lock: hooks of one session run one
// after another, and a lost update only makes the overview a moment stale.
func Mark(dir, host, session string, update func(*Presence), now time.Time) error {
	path := Path(dir, host, session)
	if path == "" {
		return nil
	}
	p, _ := Load(path) // a missing or unreadable file starts a fresh presence
	before := p.State
	update(&p)
	p.Host, p.Session, p.Seen = host, session, now
	if p.State != before || p.Since.IsZero() {
		p.Since = now
	}
	data, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode presence of session %s: %w", session, err)
	}
	return writeAtomic(dir, path, data)
}

func writeAtomic(dir, path string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	file, err := os.CreateTemp(dir, ".mark-*")
	if err != nil {
		return fmt.Errorf("write presence in %s: %w", dir, err)
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = renameRetrying(file.Name(), path, os.Rename, renameAttempts)
	}
	if err != nil {
		_ = os.Remove(file.Name()) // the temporary file is useless after a failed write
		return fmt.Errorf("write presence %s: %w", path, err)
	}
	return nil
}

// renameRetry is the pause before another attempt, well inside a hook's budget.
const renameRetry = 5 * time.Millisecond

// renameRetrying renames, trying again after a pause when it fails: Windows
// refuses to replace a file another process has open, such as a dashboard
// reading it, and that lasts only a moment.
func renameRetrying(from, to string, rename func(string, string) error, attempts int) error {
	err := rename(from, to)
	for try := 1; err != nil && try < attempts; try++ {
		time.Sleep(renameRetry)
		err = rename(from, to)
	}
	return err
}

// Forget removes a session's presence; a session that left none is not an error.
func Forget(dir, host, session string) error {
	path := Path(dir, host, session)
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove presence %s: %w", path, err)
	}
	return nil
}

// isPresenceName reports whether a directory entry is a presence file rather
// than a temporary file or something else in the hook directory.
func isPresenceName(name string) bool {
	if len(name) != presenceNameLength {
		return false
	}
	for _, c := range name {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

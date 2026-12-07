package secret

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"agenttricks/internal/failure"
)

// security is macOS's keychain command. Its exit status is the low byte of
// the Security framework's result code.
const security = "security"

const (
	keychainNotFound  = 44  // errSecItemNotFound, -25300
	keychainLocked    = 36  // errSecInteractionNotAllowed, -25308
	keychainDenied    = 51  // errSecAuthFailed, -25293
	keychainCancelled = 128 // errSecUserCanceled, -128
)

// interactiveLine is the longest line security -i reads as one command, its
// newline included; it splits longer ones (seen on macOS 26).
const interactiveLine = 4095

// keychain is the macOS login keychain, reached through security(1).
type keychain struct{ run Runner }

// Get reads with -w, which prints only the password, followed by a newline.
func (k keychain) Get(ctx context.Context, key Key) (Secret, error) {
	if err := key.validate(); err != nil {
		return Secret{}, err
	}
	out, err := k.run(ctx, []string{security, "find-generic-password", "-s", key.Service, "-a", key.Account, "-w"}, nil)
	if exitCode(err) == keychainNotFound {
		clear(out)
		return Secret{}, ErrNotFound
	}
	if err != nil {
		clear(out)
		return Secret{}, keychainFailure("read "+key.String()+" from the macOS keychain", err)
	}
	value := bytes.TrimSuffix(out, []byte("\n"))
	if decoded, ok := hexPrinted(value); ok {
		value = decoded
		defer clear(decoded)
	}
	s := New(value)
	clear(out)
	return s, nil
}

// hexPrinted undoes -w's hex: security prints a password holding a byte it
// cannot print (a newline, a control byte, UTF-8) as lower-case hex instead.
// Output is taken for hex only when it decodes to such a byte, because a
// password that is itself hex digits but decodes to printable text would
// have been printed as it is.
func hexPrinted(out []byte) ([]byte, bool) {
	if len(out) == 0 || len(out)%2 != 0 {
		return nil, false
	}
	decoded := make([]byte, hex.DecodedLen(len(out)))
	if _, err := hex.Decode(decoded, out); err != nil {
		clear(decoded)
		return nil, false
	}
	for _, b := range decoded {
		if b < 0x20 || b >= 0x7f {
			return decoded, true
		}
	}
	clear(decoded)
	return nil, false
}

// Put sends the command on the stdin of security's interactive mode, with
// the secret hex-encoded, so the secret is never an argument any process
// listing could show.
func (k keychain) Put(ctx context.Context, key Key, s Secret, label string) error {
	if err := key.validate(); err != nil {
		return err
	}
	if strings.ContainsAny(label, "\x00\r\n") {
		return errors.New("keychain label cannot hold line breaks")
	}
	line := []byte("add-generic-password -U -s " + quote(key.Service) + " -a " + quote(key.Account) + " -l " + quote(label) + " -X ")
	if room := (interactiveLine - len(line) - 1) / 2; s.Len() > room {
		// A longer line would be cut, and the entry written with part of
		// the secret, so nothing is sent.
		return failure.Newf("cannot write "+key.String()+" to the macOS keychain",
			"the login is %d bytes and security(1) takes at most %d on its input", s.Len(), room).
			WithHint("keep this login in its own account directory instead of switching it everywhere")
	}
	line = hex.AppendEncode(line, s.b)
	line = append(line, '\n')
	defer clear(line)
	out, err := k.run(ctx, []string{security, "-i"}, line)
	clear(out)
	if err != nil {
		return keychainFailure("write "+key.String()+" to the macOS keychain", err)
	}
	return nil
}

func (k keychain) Delete(ctx context.Context, key Key) error {
	if err := key.validate(); err != nil {
		return err
	}
	out, err := k.run(ctx, []string{security, "delete-generic-password", "-s", key.Service, "-a", key.Account}, nil)
	clear(out)
	if err == nil || exitCode(err) == keychainNotFound {
		return nil
	}
	return keychainFailure("delete "+key.String()+" from the macOS keychain", err)
}

// Query only generic-password attributes under ax's service. This recovers
// fragments even when older cleanup removed the header and earlier parts.
const listPartIndexes = `ObjC.import("Security")
function run(args) {
  const found = Ref()
  const status = $.SecItemCopyMatching($({
    class: "genp", svce: args[0], m_Limit: "m_LimitAll", r_Attributes: true
  }), found)
  if (status === -25300) return "[]"
  if (status !== 0) throw Error("Keychain query failed (" + status + ")")
  const prefix = args[1] + "#"
  return JSON.stringify(ObjC.deepUnwrap(found[0])
    .map(item => String(item.acct))
    .filter(name => name.startsWith(prefix))
    .map(name => name.slice(prefix.length))
    .filter(index => /^[1-9][0-9]*$/.test(index))
    .map(Number))
}`

func (k keychain) partIndexes(ctx context.Context, key Key) ([]int, error) {
	if err := key.validate(); err != nil {
		return nil, err
	}
	out, err := k.run(ctx, []string{"osascript", "-l", "JavaScript", "-e", listPartIndexes, "--", key.Service, key.Account}, nil)
	defer clear(out)
	if err != nil {
		return nil, commandFailure("list multipart entries for "+key.String(), "osascript", err)
	}
	var parts []int
	if err := json.Unmarshal(out, &parts); err != nil {
		return nil, errors.New("cannot read multipart entry numbers from the macOS keychain")
	}
	return parts, nil
}

// quote makes one word of security's interactive syntax, where double quotes
// group words and a backslash escapes the next character.
func quote(word string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(word) + `"`
}

func keychainFailure(doing string, err error) error {
	shaped := commandFailure(doing, security, err)
	var e *failure.Error
	if !errors.As(shaped, &e) {
		return shaped
	}
	switch exitCode(err) {
	case keychainLocked:
		e.Why = "the login keychain is locked"
		e.Hint = "security unlock-keychain, then run the command again"
	case keychainDenied, keychainCancelled:
		e.Why = "macOS did not allow access to the entry"
		e.Hint = "run the command again and choose Allow when macOS asks"
	}
	return e
}

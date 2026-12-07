package secret

import (
	"context"
	"errors"
	"strings"

	"agenttricks/internal/failure"
)

// secretTool is libsecret's command for the freedesktop Secret Service.
const secretTool = "secret-tool"

// The attribute names follow go-keyring, which Antigravity uses, so an entry
// ax writes back is the one the harness looks up.
const (
	serviceAttribute = "service"
	accountAttribute = "username"
)

// secretService is the Secret Service (GNOME Keyring, KWallet, KeePassXC)
// reached through secret-tool. It never falls back to a file.
type secretService struct{ run Runner }

func attributes(key Key) []string {
	return []string{serviceAttribute, key.Service, accountAttribute, key.Account}
}

// Get treats a failure with nothing on standard error as a missing entry:
// that is how secret-tool lookup reports one.
func (s secretService) Get(ctx context.Context, key Key) (Secret, error) {
	if err := key.validate(); err != nil {
		return Secret{}, err
	}
	out, err := s.run(ctx, append([]string{secretTool, "lookup"}, attributes(key)...), nil)
	if err != nil {
		clear(out)
		if exitCode(err) == 1 && strings.TrimSpace(string(stderrOf(err))) == "" {
			return Secret{}, ErrNotFound
		}
		return Secret{}, serviceFailure("read "+key.String()+" from the Secret Service", err)
	}
	found := New(out)
	clear(out)
	return found, nil
}

// Put passes the secret on stdin, which secret-tool reads to its end when it
// is not a terminal.
func (s secretService) Put(ctx context.Context, key Key, value Secret, label string) error {
	if err := key.validate(); err != nil {
		return err
	}
	argv := append([]string{secretTool, "store", "--label=" + label}, attributes(key)...)
	out, err := s.run(ctx, argv, value.Bytes())
	clear(out)
	if err != nil {
		return serviceFailure("write "+key.String()+" to the Secret Service", err)
	}
	return nil
}

func (s secretService) Delete(ctx context.Context, key Key) error {
	if err := key.validate(); err != nil {
		return err
	}
	out, err := s.run(ctx, append([]string{secretTool, "clear"}, attributes(key)...), nil)
	clear(out)
	if err == nil || (exitCode(err) == 1 && strings.TrimSpace(string(stderrOf(err))) == "") {
		return nil
	}
	return serviceFailure("delete "+key.String()+" from the Secret Service", err)
}

// noService are fragments of what secret-tool says when no Secret Service
// answers on the session bus.
var noService = []string{"org.freedesktop.secrets", "d-bus", "dbus", "no such secret collection", "cannot autolaunch"}

func serviceFailure(doing string, err error) error {
	shaped := commandFailure(doing, secretTool, err)
	var e *failure.Error
	if !errors.As(shaped, &e) || exitCode(err) < 0 {
		return shaped
	}
	stderr := strings.ToLower(string(stderrOf(err)))
	for _, fragment := range noService {
		if strings.Contains(stderr, fragment) {
			e.Why = "no Secret Service is running in this session"
			e.Hint = "start a Secret Service such as GNOME Keyring or KeePassXC, then run the command again"
			break
		}
	}
	return e
}

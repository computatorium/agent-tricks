package login

import (
	"context"
	"errors"
	"os"

	"agenttricks/internal/failure"
	"agenttricks/internal/secret"
)

// read fetches the login at l; found is false when there is none.
func (m *Manager) read(ctx context.Context, l Location) (s secret.Secret, found bool, err error) {
	if l.File != "" {
		data, err := os.ReadFile(l.File)
		if errors.Is(err, os.ErrNotExist) {
			return secret.Secret{}, false, nil
		}
		if err != nil {
			return secret.Secret{}, false, failure.File("read a login", l.File, err)
		}
		s := secret.New(data)
		clear(data)
		return s, !s.Empty(), nil
	}
	store, err := m.secureStore()
	if err != nil {
		return secret.Secret{}, false, err
	}
	s, err = store.Get(ctx, l.Key)
	if errors.Is(err, secret.ErrNotFound) {
		return secret.Secret{}, false, nil
	}
	if err != nil {
		return secret.Secret{}, false, err
	}
	return s, !s.Empty(), nil
}

// write puts a login at l: a file atomically with mode 0600, or a store
// entry labelled for the OS's own listing.
func (m *Manager) write(ctx context.Context, l Location, s secret.Secret, label string) error {
	if l.File != "" {
		data := s.Bytes()
		defer clear(data)
		if err := writeAtomic(l.File, data, 0o600); err != nil {
			return failure.File("write a login", l.File, err)
		}
		return nil
	}
	store, err := m.secureStore()
	if err != nil {
		return err
	}
	return store.Put(ctx, l.Key, s, label)
}

// erase removes the login at l; a missing one is not an error.
func (m *Manager) erase(ctx context.Context, l Location) error {
	if l.File != "" {
		if err := os.Remove(l.File); err != nil && !errors.Is(err, os.ErrNotExist) {
			return failure.File("delete a login", l.File, err)
		}
		return nil
	}
	store, err := m.secureStore()
	if err != nil {
		return err
	}
	return store.Delete(ctx, l.Key)
}

// holds reports whether a login is at l without keeping it.
func (m *Manager) holds(ctx context.Context, l Location) (bool, error) {
	s, found, err := m.read(ctx, l)
	s.Wipe()
	return found, err
}

// moveVerified writes s to l and reads it back: a login is only considered
// moved once its new place returns the same bytes.
func (m *Manager) moveVerified(ctx context.Context, l Location, s secret.Secret, label string, point string) error {
	if err := m.write(ctx, l, s, label); err != nil {
		return err
	}
	if err := m.crashAt(point); err != nil {
		return err
	}
	back, found, err := m.read(ctx, l)
	defer back.Wipe()
	if err != nil {
		return err
	}
	if !found || !back.Equal(s) {
		return failure.New("cannot move a login", l.String()+" did not return what was written to it").
			WithHint("run the command again; ax finishes or undoes the switch first")
	}
	return nil
}

func (m *Manager) crashAt(point string) error {
	if m.crash == nil {
		return nil
	}
	return m.crash(point)
}

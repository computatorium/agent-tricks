package prompts

import (
	"agenttricks/internal/failure"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"agenttricks/internal/settings"
)

type layer struct{ root, dir string }

func location(project, host string, user bool) (layer, error) {
	path, err := settings.Path(project, user)
	if err != nil {
		return layer{}, err
	}
	root := filepath.Dir(path)
	dir := "prompts"
	if !user {
		root = filepath.Dir(root)
		dir = filepath.Join(".ax", dir)
	}
	if host != "" {
		if !validName(host) {
			return layer{}, fmt.Errorf("invalid host %q", host)
		}
		dir = filepath.Join(dir, "hosts", host)
	}
	return layer{root, dir}, nil
}

const maxText = 256 << 10

func Load(project, host string) (Set, error) {
	s, err := loadDefaults()
	if err != nil {
		return nil, err
	}
	s = maps.Clone(s)
	for _, user := range []bool{true, false} {
		if err := s.loadLayer(project, "", user); err != nil {
			return nil, err
		}
		if host != "" {
			if err := s.loadLayer(project, host, user); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

func (s Set) loadLayer(project, host string, user bool) error {
	l, err := location(project, host, user)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(l.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(l.dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, item := range entries {
		key, ok := strings.CutSuffix(item.Name(), ".md")
		if key == "role.researcher" || key == "frame.research-evidence" || key == "workflow.research" {
			continue // older installations may still have overrides for retired prompts
		}
		if !ok || !promptShaped(key) {
			continue // notes such as README.md live beside prompts without breaking every plan
		}
		path := filepath.Join(l.dir, item.Name())
		if err := Validate(key); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if !item.Type().IsRegular() {
			return fmt.Errorf("expected regular prompt file at %s", path)
		}
		f, err := root.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(f, maxText+1))
		f.Close()
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(b)) == "" {
			continue // an empty file inherits the lower layer, as reset does
		}
		text, err := checkedText(string(b))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		s[key] = Entry{text, filepath.Join(l.root, path)}
	}
	return nil
}

// promptShaped reports whether a file stem names a prompt group, so only real
// attempts at a prompt (typos included) are validated and reported.
func promptShaped(key string) bool {
	group, _, ok := strings.Cut(key, ".")
	switch group {
	case "feature", "function", "review", "role", "workflow", "language":
		return ok
	}
	return false
}

func checkedText(value string) (string, error) {
	switch {
	case len(value) > maxText:
		return "", fmt.Errorf("prompt exceeds %d bytes", maxText)
	case !utf8.ValidString(value) || strings.ContainsRune(value, 0):
		return "", errors.New("prompt must be UTF-8 text without NUL bytes")
	case strings.TrimSpace(value) == "":
		return "", failure.New("cannot set an empty prompt", "a prompt needs text").Misuse().WithHint("ax prompt reset KEY goes back to the built-in text")
	}
	return value, nil
}

func Update(project, host string, user bool, key string, value *string) (string, error) {
	if err := Validate(key); err != nil {
		return "", err
	}
	l, err := location(project, host, user)
	if err != nil {
		return "", err
	}
	path := filepath.Join(l.dir, key+".md")
	absolute := filepath.Join(l.root, path)
	if value != nil {
		if _, err := checkedText(*value); err != nil {
			return "", err
		}
		if user {
			if err := os.MkdirAll(l.root, 0700); err != nil {
				return "", err
			}
		}
	}
	root, err := os.OpenRoot(l.root)
	if value == nil && errors.Is(err, fs.ErrNotExist) {
		return absolute, nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if info != nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular prompt file at %s", absolute)
	}
	if value == nil {
		err = root.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return absolute, err
	}
	if err := root.MkdirAll(l.dir, 0700); err != nil {
		return "", err
	}
	tmp := filepath.Join(l.dir, ".write-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	_, err = f.WriteString(*value)
	err = errors.Join(err, f.Close())
	if err == nil {
		err = root.Rename(tmp, path)
	}
	return absolute, err
}

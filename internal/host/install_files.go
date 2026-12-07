package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func ensureDir(root *os.Root, path string, create bool) error {
	if path == "." {
		return nil
	}
	var prefix string
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		prefix = filepath.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if create && errors.Is(err, os.ErrNotExist) {
			if err := root.Mkdir(prefix, 0755); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			info, err = root.Lstat(prefix)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected an integration directory at %s", filepath.Join(root.Name(), prefix))
		}
	}
	return nil
}

func integrationFile(root *os.Root, path string) (os.FileInfo, error) {
	if err := ensureDir(root, filepath.Dir(path), false); err != nil {
		return nil, err
	}
	return root.Lstat(path)
}

func openRegular(root *os.Root, path string, expected os.FileInfo) (*os.File, error) {
	if !expected.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular integration file at %s", filepath.Join(root.Name(), path))
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(expected, info) {
		f.Close()
		return nil, fmt.Errorf("integration file changed while opening %s", filepath.Join(root.Name(), path))
	}
	return f, nil
}

func readInstallation(root *os.Root, p integration, host string) (*installation, error) {
	return readReceipt(root, p.manifest, p, host)
}

func readReceipt(root *os.Root, path string, p integration, host string) (*installation, error) {
	info, err := integrationFile(root, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f, err := openRegular(root, path, info)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var m installation
	const maxReceipt = 32 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxReceipt+1))
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	if err == nil && len(data) <= maxReceipt && m.Host == host {
		if (p.legacySkill == "" || normalizeAGYReceipt(p, &m)) && validReceipt(p, &m) {
			return &m, nil
		}
	}
	return nil, fmt.Errorf("invalid ownership record at %s", filepath.Join(root.Name(), path))
}

func matchesDigest(root *os.Root, path string, info os.FileInfo, want string) (bool, error) {
	if !info.Mode().IsRegular() {
		return false, nil
	}
	f, err := openRegular(root, path, info)
	if err != nil {
		return false, err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(hash.Sum(nil)) == want, nil
}

func removeOwnedFile(root *os.Root, path, digest string) error {
	info, err := integrationFile(root, path)
	if err != nil {
		return err
	}
	matches, err := matchesDigest(root, path, info, digest)
	if err != nil {
		return err
	}
	last, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !matches || !os.SameFile(info, last) || info.Size() != last.Size() || !info.ModTime().Equal(last.ModTime()) {
		return fmt.Errorf("kept modified integration file at %s", filepath.Join(root.Name(), path))
	}
	return root.Remove(path)
}

func publish(root *os.Root, p integration, paths []string, id string) ([]string, error) {
	temps := make(map[string]string, len(paths))
	defer func() {
		for _, temp := range temps {
			root.Remove(temp)
		}
	}()
	for _, path := range paths {
		dir := filepath.Dir(path)
		if err := ensureDir(root, dir, true); err != nil {
			return nil, err
		}
		temp, err := stageFile(root, path, p.files[path], id)
		if err != nil {
			return nil, err
		}
		temps[path] = temp
	}
	var published []string
	for i, path := range paths {
		if err := linkOrCopy(root, temps[path], path, p.files[path]); err != nil {
			for _, linked := range slices.Backward(paths[:i]) {
				digest := fmt.Sprintf("%x", sha256.Sum256([]byte(p.files[linked])))
				if undo := removeOwnedFile(root, linked, digest); undo != nil && !errors.Is(undo, os.ErrNotExist) {
					err = errors.Join(err, undo)
				}
			}
			return nil, err
		}
		if path != p.manifest {
			published = append(published, filepath.Join(p.base, path))
		}
	}
	return published, nil
}

// linkOrCopy publishes a staged file at path without replacing anything. Hard links are the
// atomic way; file systems without them (some network and FAT mounts, Windows policies) get an
// exclusive create and copy instead.
func linkOrCopy(root *os.Root, temp, path, contents string) error {
	err := root.Link(temp, path)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	f, openErr := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if openErr != nil {
		return errors.Join(err, openErr)
	}
	_, writeErr := f.WriteString(contents)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return errors.Join(err, root.Remove(path))
	}
	return nil
}

func stageFile(root *os.Root, target, contents, id string) (string, error) {
	if id == "" {
		var err error
		id, err = stageID()
		if err != nil {
			return "", err
		}
	}
	path := stagePath(target, id)
	if err := removeStage(root, path); err != nil {
		return "", err
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(contents)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		root.Remove(path)
		return "", err
	}
	return path, nil
}

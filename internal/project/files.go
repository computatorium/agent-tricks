package project

import (
	"agenttricks/internal/failure"
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type fileSnapshot struct {
	info os.FileInfo
	data []byte
}

func ensureProjectMetadata(root *os.Root) error {
	if err := root.Mkdir(".ax", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := root.Lstat(".ax")
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a directory at %s", filepath.Join(root.Name(), ".ax"))
	}
	return nil
}

func readProjectFile(root *os.Root, path string) (fileSnapshot, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileSnapshot{}, nil
	}
	if err != nil {
		return fileSnapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, _ := root.Readlink(path) // only used to make the advice concrete
		return fileSnapshot{}, failure.Newf("cannot edit "+filepath.Join(root.Name(), path), "it is a symlink to %q and ax edits regular files only", target).WithHint("replace the link with a copy of its target, or point ax at the target's project")
	}
	if !info.Mode().IsRegular() {
		return fileSnapshot{}, fmt.Errorf("expected a regular file at %s", filepath.Join(root.Name(), path))
	}
	f, err := root.Open(path)
	if err != nil {
		return fileSnapshot{}, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return fileSnapshot{}, err
	}
	if !os.SameFile(info, actual) {
		return fileSnapshot{}, fmt.Errorf("%s changed while opening it", path)
	}
	data, err := io.ReadAll(f)
	return fileSnapshot{actual, data}, err
}

func replaceProjectFile(root *os.Root, path string, previous fileSnapshot, data []byte) error {
	if previous.info != nil && bytes.Equal(previous.data, data) {
		return nil
	}
	mode := os.FileMode(0644)
	if previous.info != nil {
		mode = previous.info.Mode().Perm()
	}
	temp := filepath.Join(filepath.Dir(path), ".ax-write-"+rand.Text())
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	actual, err := readProjectFile(root, path)
	if err != nil {
		return err
	}
	if !sameSnapshot(previous, actual) {
		return fmt.Errorf("%s changed during the update; retry with the current file", path)
	}
	return root.Rename(temp, path)
}

func sameSnapshot(old, current fileSnapshot) bool {
	if old.info == nil || current.info == nil {
		return old.info == nil && current.info == nil
	}
	return os.SameFile(old.info, current.info) && old.info.Mode() == current.info.Mode() &&
		old.info.ModTime() == current.info.ModTime() && bytes.Equal(old.data, current.data)
}

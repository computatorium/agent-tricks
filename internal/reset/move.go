package reset

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// moveTree renames src to dst, falling back to copy and delete across
// filesystems. Symlinks move as links and are never followed.
func moveTree(src, dst string) error {
	return move(src, dst, "")
}

// When restoring across filesystems, retire the complete stored item from
// its manifest path before deleting any of its contents.
func move(src, dst, retired string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	var link *os.LinkError
	if !errors.As(err, &link) || !errors.Is(link.Err, syscall.EXDEV) {
		return err
	}
	return copyMove(src, dst, retired, os.RemoveAll)
}

func copyMove(src, dst, retired string, remove func(string) error) error {
	stage, err := os.MkdirTemp(filepath.Dir(dst), ".ax-move-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage) // a partial copy is never a published backup
	copy := filepath.Join(stage, "data")
	if err := copyTree(src, copy); err != nil {
		return fmt.Errorf("copy across filesystems: %w", err)
	}
	if err := os.Rename(copy, dst); err != nil {
		return err
	}
	if retired != "" {
		if err := os.MkdirAll(filepath.Dir(retired), 0700); err != nil {
			return err
		}
		if err := os.Rename(src, retired); err != nil {
			return err
		}
		return remove(retired)
	}
	return remove(src)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case d.Type()&fs.ModeSymlink != 0:
			to, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(to, target)
		case d.Type().IsRegular():
			return copyFile(path, target, info)
		}
		return nil // skip sockets, devices and other special files
	})
}

func copyFile(src, dst string, info fs.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, info.ModTime(), info.ModTime())
}

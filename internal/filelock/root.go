package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
)

func AcquireRoot(root *os.Root, path string) (*os.File, error) {
	return AcquireRootContext(context.Background(), root, path)
}

func AcquireRootContext(ctx context.Context, root *os.Root, path string) (*os.File, error) {
	if !lockingSupported {
		return nil, unsupportedLock(path)
	}
	for {
		f, err := openLockFile(root, path)
		if errors.Is(err, errLockFileMoved) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			continue // removed or replaced by another holder's release: start over
		}
		if err != nil {
			return nil, err
		}
		if err := lock(ctx, f); err != nil {
			f.Close()
			return nil, err
		}
		if stillAt(f, func() (os.FileInfo, error) { return root.Lstat(path) }) {
			return f, nil
		}
		f.Close() // removed or replaced while we waited: lock the new file
	}
}

var errLockFileMoved = errors.New("lock file changed while opening")

func openLockFile(root *os.Root, path string) (*os.File, error) {
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if !errors.Is(err, os.ErrExist) {
		return f, err
	}
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errLockFileMoved
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular lock file at %s", path)
	}
	f, err = root.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errLockFileMoved
	}
	if err != nil {
		return nil, err
	}
	actual, statErr := f.Stat()
	if statErr != nil || !os.SameFile(info, actual) {
		f.Close()
		return nil, errLockFileMoved
	}
	return f, nil
}

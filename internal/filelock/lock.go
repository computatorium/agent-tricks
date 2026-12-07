package filelock

import (
	"context"
	"errors"
	"os"
	"time"
)

// ErrHeld is TryAcquire's error when another holder has the lock.
var ErrHeld = errors.New("the lock is held by another process")

func Acquire(path string) (*os.File, error) {
	return AcquireContext(context.Background(), path)
}

// TryAcquire takes the lock at path without waiting. When another holder has
// it, the error wraps ErrHeld, so a caller can fail fast instead of blocking.
func TryAcquire(path string) (*os.File, error) {
	if !lockingSupported {
		return nil, unsupportedLock(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	locked, err := tryLock(f)
	if err == nil && (!locked || !stillAt(f, func() (os.FileInfo, error) { return os.Stat(path) })) {
		// A lock on a replaced file cannot protect the path. Report contention
		// so the caller can reopen the path and try again.
		err = &os.PathError{Op: "acquire lock", Path: path, Err: ErrHeld}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Held reports whether another holder has the lock at path. It creates no
// file, and a lock file that does not exist is not held. When the lock is
// free, the probe holds it for a moment, so a waiter may wait one poll longer.
func Held(path string) (bool, error) {
	if !lockingSupported {
		return false, unsupportedLock(path)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close() // closing releases the lock the probe may have taken
	locked, err := tryLock(f)
	if err != nil {
		return false, err
	}
	return !locked, nil
}

func AcquireContext(ctx context.Context, path string) (*os.File, error) {
	return acquireContext(ctx, path, openOrdinaryLock)
}

func openOrdinaryLock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
}

// AcquireRemovableContext allows the final holder to remove the lock path
// before releasing its handle. Windows requires delete sharing on every opener.
func AcquireRemovableContext(ctx context.Context, path string) (*os.File, error) {
	return acquireContext(ctx, path, openRemovableLock)
}

func acquireContext(ctx context.Context, path string, open func(string) (*os.File, error)) (*os.File, error) {
	if !lockingSupported {
		return nil, unsupportedLock(path)
	}
	for {
		f, err := open(path)
		if err != nil {
			return nil, err
		}
		if err := lock(ctx, f); err != nil {
			f.Close()
			return nil, err
		}
		if stillAt(f, func() (os.FileInfo, error) { return os.Stat(path) }) {
			return f, nil
		}
		f.Close() // the path was removed or replaced while we waited: lock the new file
	}
}

// stillAt reports whether the locked file is the file now at its path. A lock
// on an unlinked file cannot exclude callers opening its former path.
func stillAt(f *os.File, stat func() (os.FileInfo, error)) bool {
	held, err := f.Stat()
	if err != nil {
		return false
	}
	current, err := stat()
	return err == nil && os.SameFile(held, current)
}

func unsupportedLock(path string) error {
	return &os.PathError{Op: "acquire lock", Path: path, Err: errors.ErrUnsupported}
}

func lock(ctx context.Context, f *os.File) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		locked, err := tryLock(f)
		if err != nil || locked {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

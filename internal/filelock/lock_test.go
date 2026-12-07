package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWaitingForLockRespectsDeadline(t *testing.T) {
	if !lockingSupported {
		t.Skip("advisory locking unavailable on this platform")
	}
	path := filepath.Join(t.TempDir(), "run.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	lock, err := AcquireContext(ctx, path)
	if lock != nil {
		lock.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("acquiring held lock: %v", err)
	}
}

func TestUnsupportedLock(t *testing.T) {
	if lockingSupported {
		t.Skip("advisory locking available on this platform")
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	absPath := filepath.Join(dir, "plain.lock")
	assertUnsupportedLock(t, absPath, func() (*os.File, error) {
		return Acquire(absPath)
	})
	assertUnsupportedLock(t, "root.lock", func() (*os.File, error) {
		return AcquireRoot(root, "root.lock")
	})

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unsupported locking created files: %v", entries)
	}
}

func assertUnsupportedLock(t *testing.T, path string, acquire func() (*os.File, error)) {
	t.Helper()
	f, err := acquire()
	if f != nil {
		f.Close()
		t.Fatalf("acquired unsupported lock %s", path)
	}
	var pathErr *os.PathError
	if !errors.Is(err, errors.ErrUnsupported) || !errors.As(err, &pathErr) || pathErr.Op != "acquire lock" || pathErr.Path != path {
		t.Fatalf("acquiring unsupported lock %s: %v", path, err)
	}
}

func TestLockFileRemovedWhileHeldIsNotReused(t *testing.T) {
	if !lockingSupported {
		t.Skip("advisory locking unavailable on this platform")
	}
	path := filepath.Join(t.TempDir(), "run.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	result := make(chan *os.File, 1)
	go func() {
		f, _ := Acquire(path)
		result <- f
	}()
	time.Sleep(100 * time.Millisecond) // let the waiter block on the old file
	if err := os.Remove(path); err != nil {
		t.Skipf("cannot remove a held lock file here: %v", err)
	}
	// A third process creates and locks the new file first.
	third, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	held.Close() // the waiter now wakes on the unlinked file
	select {
	case f := <-result:
		if f != nil {
			f.Close()
			t.Fatal("waiter locked a file that is no longer at the lock path while another process holds the new one")
		}
	case <-time.After(300 * time.Millisecond):
		// still waiting on the new file, as it should
	}
}

func TestAcquireRootRetriesAfterRemoval(t *testing.T) {
	if !lockingSupported {
		t.Skip("advisory locking unavailable on this platform")
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	held, err := AcquireRoot(root, "a.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	result := make(chan *os.File, 1)
	go func() {
		f, _ := AcquireRoot(root, "a.lock")
		result <- f
	}()
	time.Sleep(100 * time.Millisecond)
	if err := root.Remove("a.lock"); err != nil {
		t.Skipf("cannot remove a held lock file here: %v", err)
	}
	third, err := AcquireRoot(root, "a.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	held.Close()
	select {
	case f := <-result:
		if f != nil {
			f.Close()
			t.Fatal("waiter locked an unlinked file")
		}
	case <-time.After(300 * time.Millisecond):
	}
}

func TestTryAcquireAndHeldNeverWait(t *testing.T) {
	if !lockingSupported {
		t.Skip("advisory locking unavailable on this platform")
	}
	path := filepath.Join(t.TempDir(), "run.lock")
	if held, err := Held(path); err != nil || held {
		t.Fatalf("a missing lock file: held %v, %v", held, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Held created the lock file: %v", err)
	}
	first, err := TryAcquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if held, err := Held(path); err != nil || !held {
		t.Fatalf("a taken lock: held %v, %v", held, err)
	}
	second, err := TryAcquire(path)
	if second != nil {
		second.Close()
	}
	if !errors.Is(err, ErrHeld) {
		t.Fatalf("a second TryAcquire: %v, want ErrHeld", err)
	}
	first.Close()
	if held, err := Held(path); err != nil || held {
		t.Fatalf("a released lock: held %v, %v", held, err)
	}
	again, err := TryAcquire(path)
	if err != nil {
		t.Fatalf("taking a released lock: %v", err)
	}
	again.Close()
}

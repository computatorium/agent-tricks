package filelock

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestAcquireRootContextCancellation(t *testing.T) {
	if !lockingSupported {
		t.Skip("advisory locking unavailable on this platform")
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	owner, err := AcquireRoot(root, "agents.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()

	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		waiter, err := AcquireRootContext(ctx, root, "agents.lock")
		if waiter != nil {
			waiter.Close()
		}
		result <- err
	}()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("contended waiter returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("contended waiter did not return before releasing the lock")
	}
}

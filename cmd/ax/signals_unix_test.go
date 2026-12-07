//go:build unix

package main

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// A closed terminal sends SIGHUP; it must cancel the run like Ctrl-C does so
// children are stopped.
func TestHangupCancelsTheContext(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT} {
		ctx, stop := notifyContext()
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			stop()
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Errorf("%v did not cancel the context", sig)
		}
		stop()
	}
}

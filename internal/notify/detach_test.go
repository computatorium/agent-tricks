package notify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperChild is the child the detach test starts: it re-executes the test
// binary, waits, then writes a marker file.
func TestHelperChild(t *testing.T) {
	marker := os.Getenv("AX_TEST_CHILD_MARKER")
	if marker == "" {
		t.Skip("only runs as a child process")
	}
	time.Sleep(300 * time.Millisecond)
	if err := os.WriteFile(marker, []byte("done"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDetachedCommandOutlivesContext(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	t.Setenv("AX_TEST_CHILD_MARKER", marker)
	ctx, cancel := context.WithCancel(context.Background())
	run := commandRunner(true)
	if err := run(ctx, []string{os.Args[0], "-test.run=^TestHelperChild$"}); err != nil {
		t.Fatal(err)
	}
	cancel() // the hook returned
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("detached child was killed when the caller's context ended")
}

func TestCleanStripsC1Controls(t *testing.T) {
	got := clean("a\u009b31m\u009d0;x\u009cb\u0085c\x1b\x7f")
	if strings.ContainsAny(got, "\u009b\u009d\u009c\u0085\x1b\x7f") {
		t.Fatalf("control characters survived: %q", got)
	}
}

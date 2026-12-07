//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows

package tui

import (
	"agenttricks/internal/failure"
	"os"
	"runtime"
	"time"
)

var errUnsupported = failure.Unsupported("open the full-screen dashboard", runtime.GOOS, "darwin", "linux", "windows").WithHint("ax usage")

func makeRaw(in, out *os.File) (func() error, error) { return nil, errUnsupported }

func querySize(out *os.File) (Size, error) { return Size{}, errUnsupported }

func waitReadable(in *os.File, timeout time.Duration) (bool, error) { return false, errUnsupported }

func resizeTicks(done <-chan struct{}) <-chan struct{} {
	ticks := make(chan struct{})
	close(ticks)
	return ticks
}

// canSuspend is false because ax cannot open its full-screen display here.
const canSuspend = false

// watchSuspend does nothing on this platform; see canSuspend.
func (t *Terminal) watchSuspend() {}

// suspend does nothing on this platform; see canSuspend. It is never called.
func (t *Terminal) suspend() {}

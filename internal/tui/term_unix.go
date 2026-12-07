//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package tui

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// makeRaw switches the input terminal to raw mode and returns the function
// that restores the settings it found. Signals from the keyboard are turned
// off so Ctrl-C arrives as a key.
func makeRaw(in, out *os.File) (func() error, error) {
	fd := int(in.Fd())
	saved, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return nil, fmt.Errorf("read terminal settings: %w", err)
	}
	raw := *saved
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &raw); err != nil {
		return nil, fmt.Errorf("set raw mode: %w", err)
	}
	return func() error { return unix.IoctlSetTermios(fd, ioctlWriteTermios, saved) }, nil
}

func querySize(out *os.File) (Size, error) {
	size, err := unix.IoctlGetWinsize(int(out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return Size{}, fmt.Errorf("read terminal size: %w", err)
	}
	if size.Col == 0 || size.Row == 0 {
		return Size{}, fmt.Errorf("read terminal size: the terminal reports no size")
	}
	return Size{W: int(size.Col), H: int(size.Row)}, nil
}

// waitReadable reports whether the file has input, waiting up to timeout. A
// hang-up counts as readable so the reader sees the end of input.
func waitReadable(in *os.File, timeout time.Duration) (bool, error) {
	fds := []unix.PollFd{{Fd: int32(in.Fd()), Events: unix.POLLIN}}
	count, err := unix.Poll(fds, int(timeout.Milliseconds()))
	if err == unix.EINTR {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("wait for input: %w", err)
	}
	return count > 0, nil
}

// resizeTicks delivers a value whenever the window size may have changed.
func resizeTicks(done <-chan struct{}) <-chan struct{} {
	ticks := make(chan struct{}, 1)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGWINCH)
	go func() {
		defer signal.Stop(signals)
		defer close(ticks)
		for {
			select {
			case <-signals:
				select {
				case ticks <- struct{}{}:
				default: // one pending wake-up is enough
				}
			case <-done:
				return
			}
		}
	}()
	return ticks
}

// canSuspend says this platform has job control: Ctrl-Z and SIGTSTP stop the
// program and the shell's fg resumes it.
const canSuspend = true

// watchSuspend suspends the display when the process is sent SIGTSTP, for
// example by kill -TSTP from another terminal.
func (t *Terminal) watchSuspend() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTSTP)
	defer signal.Stop(signals)
	for {
		select {
		case <-signals:
			t.suspend()
		case <-t.done:
			return
		}
	}
}

// suspend leaves the alternate screen and restores the terminal, stops the
// process until it is continued, then enters raw mode and the alternate
// screen again and asks the program to redraw everything. The terminal's own
// Ctrl-Z is off in raw mode, so the Ctrl-Z key calls this too.
func (t *Terminal) suspend() {
	t.suspendMu.Lock()
	defer t.suspendMu.Unlock()
	resumed := make(chan os.Signal, 1)
	signal.Notify(resumed, syscall.SIGCONT)
	defer signal.Stop(resumed)

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	io.WriteString(t.out, leaveSequence) // best effort: the stop below is what matters
	restoreErr := t.restore()
	t.mu.Unlock()

	if restoreErr == nil { // a terminal that could not be restored is not left behind a stopped process
		stop := t.stop
		if stop == nil {
			stop = func() { syscall.Kill(syscall.Getpid(), syscall.SIGSTOP) }
		}
		stop()
		select {
		case <-resumed:
		case <-t.done:
			return
		}
	}

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	restore, err := t.raw(t.in, t.out)
	if err != nil {
		t.mu.Unlock()
		t.send(Event{Kind: EventKey, Key: Ctrl('c')}) // cannot draw any more: ask the program to end
		return
	}
	t.restore = restore
	io.WriteString(t.out, enterSequence)
	t.screen.Invalidate()
	if size, err := querySize(t.out); err == nil {
		t.size = size
	}
	size := t.size
	t.mu.Unlock()
	t.send(Event{Kind: EventResize, Size: size}) // the program redraws on any event
}

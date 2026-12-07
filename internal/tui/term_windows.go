//go:build windows

package tui

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const utf8CodePage = 65001

// makeRaw puts the console in virtual-terminal mode on both sides: input
// arrives as escape sequences without echo or line editing, and output
// understands them. The returned function restores what it found.
func makeRaw(in, out *os.File) (func() error, error) {
	inHandle, outHandle := windows.Handle(in.Fd()), windows.Handle(out.Fd())
	var inMode, outMode uint32
	if err := windows.GetConsoleMode(inHandle, &inMode); err != nil {
		return nil, fmt.Errorf("read console input mode: %w", err)
	}
	if err := windows.GetConsoleMode(outHandle, &outMode); err != nil {
		return nil, fmt.Errorf("read console output mode: %w", err)
	}
	codePage, _ := windows.GetConsoleOutputCP() // 0 on failure; restored only when it was read
	newIn := inMode&^(windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	newOut := outMode | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING
	if err := windows.SetConsoleMode(inHandle, newIn); err != nil {
		return nil, fmt.Errorf("set console input mode: %w", err)
	}
	if err := windows.SetConsoleMode(outHandle, newOut); err != nil {
		windows.SetConsoleMode(inHandle, inMode) // undo the first change; the error below is the one to report
		return nil, fmt.Errorf("enable terminal output (this console may be too old): %w", err)
	}
	windows.SetConsoleOutputCP(utf8CodePage) // best effort: a console that refuses keeps its code page
	return func() error {
		if codePage != 0 {
			windows.SetConsoleOutputCP(codePage) // best effort, as above
		}
		inErr := windows.SetConsoleMode(inHandle, inMode)
		outErr := windows.SetConsoleMode(outHandle, outMode)
		if inErr != nil {
			return inErr
		}
		return outErr
	}, nil
}

func querySize(out *os.File) (Size, error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(out.Fd()), &info); err != nil {
		return Size{}, fmt.Errorf("read console size: %w", err)
	}
	size := Size{W: int(info.Window.Right-info.Window.Left) + 1, H: int(info.Window.Bottom-info.Window.Top) + 1}
	if size.W <= 0 || size.H <= 0 {
		return Size{}, fmt.Errorf("read console size: the console reports no size")
	}
	return size, nil
}

func waitReadable(in *os.File, timeout time.Duration) (bool, error) {
	event, err := windows.WaitForSingleObject(windows.Handle(in.Fd()), uint32(timeout.Milliseconds()))
	if err != nil {
		return false, fmt.Errorf("wait for input: %w", err)
	}
	return event == windows.WAIT_OBJECT_0, nil
}

// resizeTicks polls, because a console reports window changes only as input
// records that VT input mode does not deliver.
func resizeTicks(done <-chan struct{}) <-chan struct{} {
	ticks := make(chan struct{}, 1)
	go func() {
		defer close(ticks)
		timer := time.NewTicker(250 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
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

// canSuspend is false: Windows has no SIGTSTP or job control, so Ctrl-Z is an
// ordinary key there and nothing is stopped or resumed.
const canSuspend = false

// watchSuspend does nothing on this platform; see canSuspend.
func (t *Terminal) watchSuspend() {}

// suspend does nothing on this platform; see canSuspend. It is never called.
func (t *Terminal) suspend() {}

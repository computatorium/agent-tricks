package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"agenttricks/internal/ui"
)

// Sequences written when entering and leaving the full-screen display:
// alternate screen, hidden cursor and no automatic line wrap.
const (
	enterSequence = "\x1b[?1049h\x1b[?25l\x1b[?7l"
	leaveSequence = "\x1b[0m\x1b[?7h\x1b[?25h\x1b[?1049l"
)

// escapeWait is how long a lone escape byte waits for the rest of a sequence
// before it counts as the Escape key. A key held down or a slow link can end
// a read in the middle of an arrow key.
const escapeWait = 25 * time.Millisecond

// ErrUnavailable marks a terminal that cannot run a full-screen display: a
// console that refuses raw mode or reports no size. Callers fall back to
// plain output.
var ErrUnavailable = errors.New("this terminal cannot show a full-screen display")

// inputPoll is how often the input reader looks up from a blocking read to
// see that the terminal is closing.
const inputPoll = 100 * time.Millisecond

// Terminal is the real terminal: raw input, the alternate screen and a hidden
// cursor, all restored by Close. It implements Device.
type Terminal struct {
	in, out *os.File
	theme   Theme
	screen  *Screen
	restore func() error

	raw  func(in, out *os.File) (func() error, error) // makeRaw, replaced in tests
	stop func()                                       // stops the process for a suspend; nil sends SIGSTOP

	suspendMu sync.Mutex // one suspend at a time

	events chan Event
	done   chan struct{} // closed by Close
	eof    chan struct{} // closed when the input ends

	mu     sync.Mutex // guards size, screen and closed
	size   Size
	closed bool
}

// Open puts the terminal in raw mode on the alternate screen with the cursor
// hidden, and starts delivering events. in and out are normally os.Stdin and
// os.Stdout. caps are the capabilities the caller worked out, from the
// output.* settings and the harness caller, so colour and glyphs follow them.
// The caller must Close it, including on a panic path; to restore on
// termination signals too, use RestoreOnSignal. A terminal that cannot show a
// full-screen display gives an error that wraps ErrUnavailable.
func Open(in, out *os.File, caps ui.Caps) (*Terminal, error) {
	size, err := querySize(out)
	if err != nil {
		return nil, fmt.Errorf("open the terminal: %w: %w", ErrUnavailable, err)
	}
	t := &Terminal{
		in: in, out: out, size: size, raw: makeRaw,
		theme:  NewTheme(caps, os.Getenv),
		events: make(chan Event, 64),
		done:   make(chan struct{}),
		eof:    make(chan struct{}),
	}
	t.screen = NewScreen(out, t.theme.Depth)
	if t.restore, err = t.raw(in, out); err != nil {
		return nil, fmt.Errorf("open the terminal: %w: %w", ErrUnavailable, err)
	}
	if _, err := io.WriteString(out, enterSequence); err != nil {
		return nil, errors.Join(fmt.Errorf("open the terminal: %w", err), t.restore())
	}
	go t.readInput()
	go t.watchSize()
	go t.watchSuspend()
	return t, nil
}

// Size implements Device.
func (t *Terminal) Size() Size {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size
}

// Theme implements Device.
func (t *Terminal) Theme() Theme { return t.theme }

// Read implements Device.
func (t *Terminal) Read(ctx context.Context, timeout time.Duration) (Event, bool, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case event := <-t.events:
		return event, true, nil
	case <-t.eof:
		select { // deliver what was typed before the input ended
		case event := <-t.events:
			return event, true, nil
		default:
			return Event{}, false, io.EOF
		}
	case <-ctx.Done():
		return Event{}, false, ctx.Err()
	case <-timer.C:
		return Event{}, false, nil
	}
}

// Draw implements Device.
func (t *Terminal) Draw(b *Buffer) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return os.ErrClosed
	}
	if _, err := t.screen.Render(b); err != nil {
		return fmt.Errorf("draw the screen: %w", err)
	}
	return nil
}

// Close leaves the alternate screen, shows the cursor and restores the
// terminal modes. Calling it again does nothing.
func (t *Terminal) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	close(t.done)
	_, writeErr := io.WriteString(t.out, leaveSequence)
	if err := t.restore(); err != nil {
		return fmt.Errorf("restore the terminal: %w", err)
	}
	if writeErr != nil {
		return fmt.Errorf("restore the terminal: %w", writeErr)
	}
	return nil
}

// RestoreOnSignal restores the terminal when the process receives SIGINT,
// SIGTERM or SIGHUP, then calls then with the signal so the caller can stop
// its loop; it never exits the process itself. Call the returned function to
// stop watching.
func (t *Terminal) RestoreOnSignal(then func(os.Signal)) (stop func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	stopped := make(chan struct{})
	go func() {
		select {
		case sig := <-signals:
			t.Close() // best effort: the process is being terminated and the caller has no way to act on a failure
			if then != nil {
				then(sig)
			}
		case <-stopped:
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			signal.Stop(signals)
			close(stopped)
		})
	}
}

// readInput decodes keys from the input until the terminal closes.
func (t *Terminal) readInput() {
	defer close(t.eof)
	buffer := make([]byte, 256)
	var pending []byte
	for {
		select {
		case <-t.done:
			return
		default:
		}
		ready, err := waitReadable(t.in, inputPoll)
		if err != nil {
			return
		}
		if !ready {
			continue
		}
		count, err := t.in.Read(buffer)
		pending = append(pending, buffer[:count]...)
		keys, rest := decodeKeys(pending, false)
		pending = append(pending[:0], rest...)
		if err == nil && len(pending) == 1 && pending[0] == byteEscape {
			// A lone escape is the Escape key only when nothing follows it
			// at once; otherwise it begins an arrow key split across reads.
			ready, waitErr := waitReadable(t.in, escapeWait)
			if waitErr != nil {
				return
			}
			if !ready {
				keys = append(keys, Key{Code: KeyEscape})
				pending = pending[:0]
			}
		}
		for _, key := range keys {
			if key == Ctrl('z') && canSuspend {
				t.suspend() // raw mode turned the terminal's own Ctrl-Z off, so do what it would have done
				continue
			}
			if !t.send(Event{Kind: EventKey, Key: key}) {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// watchSize reports a resize when the size changes. On Unix it wakes on
// SIGWINCH; elsewhere it polls.
func (t *Terminal) watchSize() {
	for range resizeTicks(t.done) {
		size, err := querySize(t.out)
		t.mu.Lock()
		changed := err == nil && size != t.size && !t.closed
		if changed {
			t.size = size
			t.screen.Invalidate()
		}
		t.mu.Unlock()
		if changed && !t.send(Event{Kind: EventResize, Size: size}) {
			return
		}
	}
}

// send queues an event, giving up when the terminal closes.
func (t *Terminal) send(event Event) bool {
	select {
	case t.events <- event:
		return true
	case <-t.done:
		return false
	}
}

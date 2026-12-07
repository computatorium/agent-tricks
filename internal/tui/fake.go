package tui

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Fake is a Device for tests: a terminal of fixed size that nothing real is
// behind. It runs the real Screen, then reads the bytes the Screen wrote back
// into a text grid, so a test sees what a person would see.
type Fake struct {
	events chan Event

	mu       sync.Mutex
	size     Size
	screen   *Screen
	out      bytes.Buffer
	all      bytes.Buffer // every byte of every Draw
	grid     [][]rune
	gridSize Size
	cursorX  int
	cursorY  int
	frames   []int
	closed   bool
	theme    Theme
	done     chan struct{}
}

// NewFake returns a fake terminal with a Unicode, true-colour theme.
func NewFake(width, height int) *Fake {
	f := &Fake{events: make(chan Event, 1024), size: Size{width, height}, theme: DefaultTheme(), done: make(chan struct{})}
	f.screen = NewScreen(&f.out, DepthTrueColor)
	f.resetGrid(f.size)
	return f
}

// SetTheme replaces the theme, for tests of the ASCII fallbacks.
func (f *Fake) SetTheme(theme Theme) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theme = theme
}

// Send queues key presses.
func (f *Fake) Send(keys ...Key) {
	for _, key := range keys {
		f.events <- Event{Kind: EventKey, Key: key}
	}
}

// SendText queues what typing text would produce: each character, with \t,
// \r and \x1b decoded as the keys they are.
func (f *Fake) SendText(text string) {
	keys, _ := DecodeKeys([]byte(text))
	f.Send(keys...)
}

// Resize changes the size and queues a resize event.
func (f *Fake) Resize(width, height int) {
	f.mu.Lock()
	f.size = Size{width, height}
	f.mu.Unlock()
	f.events <- Event{Kind: EventResize, Size: Size{width, height}}
}

// Size implements Device.
func (f *Fake) Size() Size {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.size
}

// Theme implements Device.
func (f *Fake) Theme() Theme {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.theme
}

// Read implements Device.
func (f *Fake) Read(ctx context.Context, timeout time.Duration) (Event, bool, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case event := <-f.events:
		return event, true, nil
	case <-f.done:
		return Event{}, false, io.EOF
	case <-ctx.Done():
		return Event{}, false, ctx.Err()
	case <-timer.C:
		return Event{}, false, nil
	}
}

// Draw implements Device and records the bytes the frame took.
func (f *Fake) Draw(b *Buffer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.out.Reset()
	count, err := f.screen.Render(b)
	if err != nil {
		return err
	}
	f.frames = append(f.frames, count)
	f.all.Write(f.out.Bytes())
	if f.gridSize != b.Size() {
		f.resetGrid(b.Size())
	}
	f.interpret(f.out.Bytes())
	return nil
}

// Close implements Device.
func (f *Fake) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.done)
	}
	return nil
}

// BytesWritten lists, for each Draw so far, how many bytes it wrote.
func (f *Fake) BytesWritten() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.frames...)
}

// Written is every byte the screen wrote so far, for tests that check what
// must never reach a terminal.
func (f *Fake) Written() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.all.String()
}

// Lines is the screen as text, one string per row with trailing spaces
// removed.
func (f *Fake) Lines() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	lines := make([]string, len(f.grid))
	for y, row := range f.grid {
		lines[y] = strings.TrimRight(strings.ReplaceAll(string(row), string(continuation), ""), " ")
	}
	return lines
}

func (f *Fake) resetGrid(size Size) {
	f.gridSize = size
	f.grid = make([][]rune, size.H)
	for y := range f.grid {
		f.grid[y] = []rune(strings.Repeat(" ", size.W))
	}
	f.cursorX, f.cursorY = 0, 0
}

// interpret applies the escape sequences and text of one frame to the grid.
// Only the sequences Screen writes are understood: CUP, erase screen and SGR.
func (f *Fake) interpret(data []byte) {
	for i := 0; i < len(data); {
		if data[i] != byteEscape {
			r, size := utf8.DecodeRune(data[i:])
			f.put(r)
			i += size
			continue
		}
		end := i + 2
		for end < len(data) && (data[end] < 0x40 || data[end] > 0x7e) {
			end++
		}
		if end >= len(data) {
			return
		}
		f.control(data[end], string(data[i+2:end]))
		i = end + 1
	}
}

func (f *Fake) control(final byte, params string) {
	switch final {
	case 'H':
		row, column, _ := strings.Cut(params, ";")
		y, _ := strconv.Atoi(row)    // a malformed position moves to the origin
		x, _ := strconv.Atoi(column) // the Screen only writes well-formed ones
		f.cursorY, f.cursorX = max(y-1, 0), max(x-1, 0)
	case 'J':
		for y := range f.grid {
			for x := range f.grid[y] {
				f.grid[y][x] = ' '
			}
		}
	}
}

func (f *Fake) put(r rune) {
	width := RuneWidth(r)
	if f.cursorY < len(f.grid) && f.cursorX+width <= len(f.grid[f.cursorY]) && width > 0 {
		f.grid[f.cursorY][f.cursorX] = r
		if width == 2 {
			f.grid[f.cursorY][f.cursorX+1] = continuation
		}
	}
	f.cursorX += width
}

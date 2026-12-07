// Package tui is the terminal layer: raw input, key decoding, a cell buffer,
// a diffing screen and the widgets a full-screen program draws with. It is
// responsible for the full-screen terminal display.
package tui

import (
	"context"
	"time"
)

// EventKind says what an Event carries.
type EventKind int

const (
	EventKey    EventKind = iota + 1 // Event.Key is set
	EventResize                      // Event.Size is the new size
)

// Event is one thing that happened at the terminal.
type Event struct {
	Kind EventKind
	Key  Key
	Size Size
}

// Device is what a full-screen program talks to: a real Terminal, or a Fake
// in tests.
type Device interface {
	// Size is the current width and height in cells.
	Size() Size
	// Read waits up to timeout for the next event. ok is false when the
	// timeout passed with nothing to report. It returns the context's error
	// when ctx ends and io.EOF when the input is closed.
	Read(ctx context.Context, timeout time.Duration) (event Event, ok bool, err error)
	// Draw shows the buffer, writing only the cells that changed since the
	// previous call. After a resize the next Draw repaints everything.
	Draw(b *Buffer) error
	// Theme says how colour and glyphs should be chosen for this terminal.
	Theme() Theme
	// Close restores the terminal. It is safe to call more than once.
	Close() error
}

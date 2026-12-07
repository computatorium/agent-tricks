//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// A lone ESC is Escape only when nothing follows within escapeWait; an arrow
// split across two reads stays an arrow.
func TestReadInputSettlesALoneEscape(t *testing.T) {
	for _, test := range []struct {
		name   string
		second string
		want   []Key
	}{
		{"split arrow", "[A", []Key{{Code: KeyUp}}},
		{"real escape", "", []Key{{Code: KeyEscape}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			term := &Terminal{in: r, events: make(chan Event, 8), done: make(chan struct{}), eof: make(chan struct{})}
			go term.readInput()
			defer func() { close(term.done); <-term.eof }() // the reader must stop before the pipe closes
			w.WriteString("\x1b")
			if test.second != "" {
				time.Sleep(5 * time.Millisecond) // well inside escapeWait
				w.WriteString(test.second)
			}
			select {
			case event := <-term.events:
				if event.Key != test.want[0] {
					t.Errorf("got %+v, want %+v", event.Key, test.want[0])
				}
			case <-time.After(2 * time.Second):
				t.Fatal("no key arrived")
			}
			select {
			case event := <-term.events:
				t.Errorf("unexpected extra key %+v", event.Key)
			case <-time.After(60 * time.Millisecond):
			}
		})
	}
}

// Suspending restores the terminal before the process stops, and resuming
// enters raw mode and the alternate screen again and asks for a redraw.
func TestSuspendRestoresAndResumes(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	var restored, raws, stops atomic.Int32
	term := &Terminal{
		out: out, size: Size{W: 10, H: 4}, screen: NewScreen(out, DepthNone),
		events: make(chan Event, 4), done: make(chan struct{}),
		restore: func() error { restored.Add(1); return nil },
		raw:     func(in, out *os.File) (func() error, error) { raws.Add(1); return func() error { return nil }, nil },
		stop: func() {
			stops.Add(1)
			if restored.Load() != 1 || raws.Load() != 0 {
				t.Errorf("the terminal must be restored before the stop")
			}
			syscall.Kill(syscall.Getpid(), syscall.SIGCONT)
		},
	}
	term.suspend()
	if stops.Load() != 1 || raws.Load() != 1 {
		t.Errorf("stops %d, raw mode entered %d times", stops.Load(), raws.Load())
	}
	data, _ := os.ReadFile(out.Name())
	text := string(data)
	if left, enter := strings.Index(text, leaveSequence), strings.Index(text, enterSequence); left < 0 || enter < left {
		t.Errorf("output %q should leave the alternate screen, then enter it again", text)
	}
	select {
	case event := <-term.events:
		if event.Kind != EventResize {
			t.Errorf("resume event = %+v, want a resize to force a redraw", event)
		}
	default:
		t.Error("no redraw was requested after resuming")
	}
}

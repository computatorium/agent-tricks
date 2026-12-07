package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"testing"
	"time"

	"agenttricks/internal/ui"
)

var _ = []Device{(*Terminal)(nil), (*Fake)(nil)}

func TestFakeDeliversKeysAndResizes(t *testing.T) {
	fake := NewFake(40, 10)
	fake.SendText("ab\t")
	fake.Send(Key{Code: KeyEnter})
	fake.Resize(50, 12)
	var kinds []EventKind
	var keys []Key
	for {
		event, ok, err := fake.Read(context.Background(), time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		kinds = append(kinds, event.Kind)
		if event.Kind == EventKey {
			keys = append(keys, event.Key)
		}
	}
	if want := []Key{Char('a'), Char('b'), {Code: KeyTab}, {Code: KeyEnter}}; !reflect.DeepEqual(keys, want) {
		t.Errorf("keys = %v", keys)
	}
	if kinds[len(kinds)-1] != EventResize || fake.Size() != (Size{50, 12}) {
		t.Errorf("kinds = %v size = %v", kinds, fake.Size())
	}
}

func TestFakeReadEnds(t *testing.T) {
	fake := NewFake(10, 2)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := fake.Read(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled read: %v", err)
	}
	fake.Close()
	fake.Close() // safe twice
	if _, _, err := fake.Read(context.Background(), time.Second); !errors.Is(err, io.EOF) {
		t.Errorf("read after close: %v", err)
	}
}

func TestFakeShowsWhatTheScreenWrote(t *testing.T) {
	fake := NewFake(20, 3)
	b := NewBuffer(20, 3)
	b.Text(b.Bounds(), 2, 0, "first", Style{FG: RGB(1, 2, 3)})
	b.Text(b.Bounds(), 0, 2, "last", Style{})
	if err := fake.Draw(b); err != nil {
		t.Fatal(err)
	}
	if want := []string{"  first", "", "last"}; !reflect.DeepEqual(fake.Lines(), want) {
		t.Errorf("lines = %q", fake.Lines())
	}

	if err := fake.Draw(b); err != nil {
		t.Fatal(err)
	}
	b.Text(b.Bounds(), 0, 2, "L", Style{})
	fake.Draw(b)
	written := fake.BytesWritten()
	if len(written) != 3 || written[0] == 0 || written[1] != 0 || written[2] == 0 || written[2] > 12 {
		t.Errorf("bytes per frame = %v", written)
	}
	if got := fake.Lines()[2]; got != "Last" {
		t.Errorf("after the small change: %q", got)
	}
}

func TestFakeResizeRepaintsOnce(t *testing.T) {
	fake := NewFake(10, 2)
	b := NewBuffer(10, 2)
	b.Text(b.Bounds(), 0, 0, "hi", Style{})
	fake.Draw(b)
	fake.Resize(12, 3)
	bigger := NewBuffer(12, 3)
	bigger.Text(bigger.Bounds(), 0, 0, "hi", Style{})
	fake.Draw(bigger)
	fake.Draw(bigger)
	written := fake.BytesWritten()
	if written[1] == 0 || written[2] != 0 {
		t.Errorf("resize must repaint once then go quiet: %v", written)
	}
	if lines := fake.Lines(); len(lines) != 3 || lines[0] != "hi" {
		t.Errorf("lines = %q", lines)
	}
}

func TestOpenRefusesWhatIsNotATerminal(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	_, err = Open(file, file, ui.Caps{})
	if err == nil {
		t.Fatal("a regular file is not a terminal")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("error %v should wrap ErrUnavailable so callers can fall back to plain output", err)
	}
}

package dash

import (
	"context"
	"testing"
	"time"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

// testModel is a model on a fake terminal with no background goroutines: the
// tests feed it keys and snapshots and draw frames themselves.
func testModel(t *testing.T, width, height int, unicode bool) *model {
	t.Helper()
	dev := tui.NewFake(width, height)
	if !unicode {
		theme := tui.DefaultTheme()
		theme.Unicode = false
		dev.SetTheme(theme)
	}
	o := Options{Device: dev, Session: testSession(t), Settings: settings.Default(), Now: func() time.Time { return now }}.withDefaults()
	m, err := newModel(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	m.loaded.Store(true)
	m.haveAny = true
	return m
}

// adopt makes a snapshot the one on screen, as the snapshot goroutine does.
func (m *model) adopt(s usage.Snapshot) {
	m.snap, m.snapSeq = s, m.snapSeq+1
}

// send delivers keys to the model.
func (m *model) send(keys ...tui.Key) {
	for _, key := range keys {
		m.handle(tui.Event{Kind: tui.EventKey, Key: key})
	}
}

// frameAt draws a frame at a time and returns its lines.
func (m *model) frameAt(at time.Time) []string {
	size := m.o.Device.Size()
	m.buf.Resize(size.W, size.H)
	m.buf.Clear(tui.Style{})
	m.drawFrame(m.buf, m.o.Device.Theme(), at)
	return m.buf.Lines()
}

func (m *model) frame() []string { return m.frameAt(now) }

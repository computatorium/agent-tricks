package dash

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/tui"
)

const (
	idleTick  = 100 * time.Millisecond // how often a quiet loop looks for new data and a new second
	sweepTick = 33 * time.Millisecond  // while the logo sweeps in
)

// frameKey is everything a frame depends on besides the snapshot's content:
// when it is unchanged the frame is not rebuilt and nothing is written.
type frameKey struct {
	version  uint64
	gen      uint64
	size     tui.Size
	second   int64
	progress int
	sweep    int
	loaded   bool
	note     string
	posted   uint64 // results of background work that the loop adopted or is about to
}

// Run shows the dashboard until the user quits or ctx ends. It closes the
// device, restoring the terminal, on every way out, and before it waits for
// background work to finish.
func Run(ctx context.Context, o Options) (err error) {
	o = o.withDefaults()
	closed := false
	closeDevice := func() {
		if !closed {
			closed = true
			err = errors.Join(err, o.Device.Close())
		}
	}
	defer closeDevice() // also on a panic on this goroutine
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m, err := newModel(ctx, o)
	if err != nil {
		return err
	}
	m.cancel = cancel
	// The first frame appears before any log is read.
	if err := m.drawIfChanged(); err != nil {
		return err
	}
	m.start(ctx)
	defer func() {
		cancel()
		closeDevice() // restore the terminal first: a scan may take a while to notice the cancel
		m.wg.Wait()
		err = errors.Join(err, m.failed())
	}()
	return m.loop(ctx)
}

// start runs the background goroutines: the log reader and the aggregator.
func (m *model) start(ctx context.Context) {
	for _, work := range []func(context.Context){m.refreshLoop, m.snapshotLoop} {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.guard(func() { work(ctx) })
		}()
	}
}

// guard runs fn and turns a panic into a failure: the terminal is restored
// and the dashboard ends with an error, instead of the process dying with
// the terminal still in raw mode on the alternate screen.
func (m *model) guard(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			m.fail(fmt.Errorf("the dashboard stopped on an internal error: %v\nhint: ax usage shows the same data without the dashboard; please report this error", r))
		}
	}()
	fn()
}

// fail records the first failure, restores the terminal at once and stops
// the loop.
func (m *model) fail(err error) {
	m.failMu.Lock()
	if m.failure == nil {
		m.failure = err
	}
	m.failMu.Unlock()
	if m.o.Device != nil {
		m.o.Device.Close() // restore the terminal first; Run reports the failure
	}
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *model) failed() error {
	m.failMu.Lock()
	defer m.failMu.Unlock()
	return m.failure
}

// loop draws when something changed, then waits for a key, a resize or the
// next tick.
func (m *model) loop(ctx context.Context) error {
	for {
		m.applyPosted()
		m.pollLayout(time.Now())
		if err := m.drawIfChanged(); err != nil {
			return err
		}
		timeout := idleTick
		if m.sweeping(m.o.Now()) {
			timeout = sweepTick
		}
		event, ok, err := m.o.Device.Read(ctx, timeout)
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, context.Canceled):
			return nil // the terminal went away or the caller stopped us: a normal end
		case err != nil:
			return err
		case ok && m.handle(event):
			return nil
		}
	}
}

func (m *model) sweeping(now time.Time) bool {
	return m.logoShown != "" && now.Sub(m.sweepStart) < sweepDuration
}

func (m *model) currentKey(size tui.Size, now time.Time) frameKey {
	key := frameKey{
		version: m.version, gen: m.dataGen.Load(), size: size, second: now.Unix(),
		loaded: m.loaded.Load(), note: m.lastNote(), posted: m.postSeq.Load(),
	}
	if !key.loaded {
		key.progress = int(math.Round(m.fraction() * 100))
	}
	if m.sweeping(now) {
		key.sweep = int(now.Sub(m.sweepStart) * 30 / time.Second) // about 30 frames a second
	}
	return key
}

// drawIfChanged builds and shows a frame when its key changed.
func (m *model) drawIfChanged() error {
	dev := m.o.Device
	now := m.o.Now()
	key := m.currentKey(dev.Size(), now)
	if m.drawn && key == m.drawnKey {
		return nil
	}
	m.ensureSnapshot(now)
	m.trackLogo(now)
	size := dev.Size()
	m.buf.Resize(size.W, size.H)
	m.buf.Clear(tui.Style{})
	m.drawFrame(m.buf, dev.Theme(), now)
	// Taken after the logo was tracked, so a sweep that just began is in the key.
	m.drawn, m.drawnKey = true, m.currentKey(size, now)
	return dev.Draw(m.buf)
}

// trackLogo starts a sweep when the logo to show changed.
func (m *model) trackLogo(now time.Time) {
	name := m.logoName()
	if name != m.logoShown {
		m.logoPrevious, m.logoShown, m.sweepStart = m.logoShown, name, now
	}
}

// Refresh logs independently of the single provider worker. Reconfiguration
// joins the old worker before replacing its engine or starting another.
func (m *model) refreshLoop(ctx context.Context) {
	stopProviders := m.startProviderPolls(ctx)
	defer func() { stopProviders() }()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case cfg := <-m.reconf:
			stopProviders()
			// New settings: the engine starts empty, so show the reading
			// state until the scan under them has finished.
			m.loaded.Store(false)
			m.progress.Store(0)
			m.changed()
			if err := m.o.Session.Reconfigure(cfg); err != nil {
				m.setNote(err.Error())
			}
			m.dataGen.Add(1)
			stopProviders = m.startProviderPolls(ctx)
		case <-timer.C:
		}
		m.refreshOnce(ctx)
		timer.Reset(time.Duration(m.interval.Load()))
	}
}

func (m *model) refreshOnce(ctx context.Context) {
	if !m.loaded.Load() {
		m.readActivity(ctx) // cheap, so the agents screen need not wait for the first log scan
	}
	if m.o.beforeRefresh != nil {
		m.o.beforeRefresh(ctx)
	}
	changed, err := m.o.Session.RefreshLocal(ctx, func(fraction float64) {
		previous := math.Float64frombits(m.progress.Swap(math.Float64bits(fraction)))
		if !m.loaded.Load() && int(previous*10) != int(fraction*10) {
			m.changed()
		}
	})
	if err != nil && ctx.Err() == nil {
		m.setNote("reading logs failed: " + err.Error())
	}
	first := !m.loaded.Swap(true)
	if changed || first {
		m.dataGen.Add(1)
		m.changed()
	}
	if _, err := m.o.Session.RaiseAlerts(ctx, m.o.Notify); err != nil && ctx.Err() == nil {
		m.setNote(err.Error())
	}
	m.readActivity(ctx)
	m.readLogins()
}

// readActivity reads the work in progress on the refresh goroutine and posts
// it when it changed, or when its minute did, so ages stay right without a
// redraw on every refresh.
func (m *model) readActivity(ctx context.Context) {
	if m.o.Activity == nil {
		return
	}
	work, err := m.o.Activity.Read(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.setNote("reading activity failed: " + err.Error())
		}
		return
	}
	work.Loaded = true
	if sameWork(m.workSeen, work) {
		return
	}
	m.workSeen = work
	m.post(func(m *model) { m.work, m.workSeq = work, m.workSeq+1 })
}

// sameWork ignores differences in the read timestamp within the same minute.
func sameWork(a, b activity.Overview) bool {
	if !a.At.Truncate(time.Minute).Equal(b.At.Truncate(time.Minute)) {
		return false
	}
	a.At, b.At = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

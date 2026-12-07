package awake

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"time"
)

// Hold runs inside the detached holder process. It keeps the inhibitor
// running while owners remain and conditions allow, and exits when the last
// owner is gone, the timeout passes or ctx ends. The inhibitor ends with it.
func (m *Manager) Hold(ctx context.Context) error {
	// SetThreadExecutionState belongs to one thread, so every tick stays on it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := &holder{m: m}
	defer h.stop()
	for {
		done, err := h.tick(ctx)
		if err != nil && ctx.Err() != nil {
			return nil // cancelled mid-pass: the deferred stop releases the hold
		}
		if done || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(m.Interval):
		}
	}
}

type holder struct {
	m      *Manager
	stops  []func()
	exited []<-chan struct{}
	flags  uint32
	sig    string // the targets the running inhibitors were built for
}

func (h *holder) active() bool { return len(h.stops) > 0 || h.flags != 0 }

func (h *holder) stop() {
	for _, stop := range h.stops {
		stop()
	}
	h.stops, h.exited = nil, nil
	if h.flags != 0 {
		_ = h.m.SetExecState(esContinuous) // clearing on the way out; the OS clears it at exit anyway
		h.flags = 0
	}
}

// crashed reports an inhibitor that exited by itself.
func (h *holder) crashed() bool {
	for _, ch := range h.exited {
		select {
		case <-ch:
			return true
		default:
		}
	}
	return false
}

// tick does one pass: returns done when the holder should exit.
func (h *holder) tick(ctx context.Context) (bool, error) {
	m := h.m
	finished := false
	err := m.locked(ctx, func() error {
		r, err := m.load()
		if err != nil {
			return err
		}
		if r.Holder != 0 && r.Holder != m.Self() {
			finished = true // another holder took over
			return nil
		}
		m.live(&r)
		now := m.Now()
		if len(r.Owners) == 0 {
			if r.EmptySince.IsZero() {
				r.EmptySince = now
			}
			if now.Sub(r.EmptySince) >= r.Config.Linger {
				h.stop()
				finished = true
				return m.finish(ctx, r)
			}
		}
		plan := m.ownerPlan(ctx, &r, m.Self())
		if err := m.reconcileLid(ctx, &r, plan); err != nil {
			r.Notes = append(r.Notes, err.Error())
			if !r.LidApplied {
				r.Targets = slices.DeleteFunc(r.Targets, func(t Target) bool { return t == TargetLid })
			}
		}
		if r.Paused != "" {
			h.stop()
		} else if err := h.ensure(ctx, plan); err != nil {
			r.Paused = "inhibitor failed: " + err.Error()
		}
		r.Active, r.Holder, r.Heartbeat = h.active() || r.LidApplied, m.Self(), now
		return m.save(r)
	})
	return finished, err
}

// finish ends the hold: the holder is leaving, so the record goes unless an
// undo is still pending. The holder runs in the background with no terminal,
// so it never runs sudo; a sudo undo stays recorded for ax awake off, and
// status names the exact command.
func (m *Manager) finish(ctx context.Context, r record) error {
	pending, _ := m.restore(ctx, r.Restore, false)
	if len(pending) > 0 {
		return m.save(record{Restore: pending})
	}
	m.clear()
	return nil
}

// ensure starts the inhibitors the plan needs and restarts any that died.
func (h *holder) ensure(ctx context.Context, plan Plan) error {
	sig := fmt.Sprint(plan.Supported)
	if h.active() && !h.crashed() && sig == h.sig {
		return nil // a later acquire with other targets falls through and restarts
	}
	h.stop()
	for _, argv := range plan.Inhibitors {
		stop, exited, err := h.m.Start(ctx, argv)
		if err != nil {
			h.stop()
			return err
		}
		h.stops = append(h.stops, stop)
		h.exited = append(h.exited, exited)
	}
	if plan.ExecState != 0 {
		if err := h.m.SetExecState(plan.ExecState); err != nil {
			h.stop()
			return err
		}
		h.flags = plan.ExecState
	}
	h.sig = sig
	return nil
}

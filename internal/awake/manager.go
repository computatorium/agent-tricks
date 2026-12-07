package awake

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/filelock"
	"agenttricks/internal/process"
)

// heartbeatStale is how many intervals of silence mark a holder as gone.
const heartbeatStale = 4

// Manager holds keep-awake state in Dir and talks to the OS through the
// injected functions, so tests cover every platform without touching power.
type Manager struct {
	Dir      string
	Platform Platform
	Interval time.Duration
	SysPower string // /sys/class/power_supply, for tests

	Now   func() time.Time
	Alive func(pid int) bool
	Has   func(name string) bool
	// Output runs argv to completion and returns its stdout.
	Output func(ctx context.Context, argv []string) ([]byte, error)
	// Run runs argv to completion with the terminal attached, for steps that
	// may ask for a sudo password.
	Run func(ctx context.Context, argv []string) error
	// Start launches a long-lived inhibitor and returns how to stop it and a
	// channel closed when it exits.
	Start func(ctx context.Context, argv []string) (stop func(), exited <-chan struct{}, err error)
	// Spawn starts the detached holder process and returns its pid.
	Spawn func() (int, error)
	// Kill ends the holder process.
	Kill func(pid int) error
	// Power reports the power source; nil uses the platform probe.
	Power func(ctx context.Context) (PowerState, error)
	// SetExecState applies Windows execution-state flags on the caller's thread.
	SetExecState func(flags uint32) error
	Self         func() int
}

// NewManager builds a Manager for this machine.
func NewManager() *Manager {
	m := &Manager{
		Dir:          stateDir(),
		Platform:     currentPlatform(),
		Interval:     5 * time.Second,
		SysPower:     "/sys/class/power_supply",
		Now:          time.Now,
		Alive:        processAlive,
		Has:          func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		Output:       commandOutput,
		Run:          commandRun,
		Start:        startInhibitor,
		Spawn:        spawnHolder,
		Kill:         killProcess,
		SetExecState: setExecState,
		Self:         os.Getpid,
	}
	return m
}

// stateDir is where keep-awake state lives: AX_STATE_DIR, else under the
// user's config directory, matching where hooks keep theirs so uninstall
// finds one state root.
func stateDir() string {
	dir, err := dirs.StateOf(dirs.Awake)
	if err != nil {
		// Without a home the hold still works for this boot.
		return filepath.Join(os.TempDir(), "ax-awake")
	}
	return dir
}

func commandOutput(ctx context.Context, argv []string) ([]byte, error) {
	return process.Output(ctx, process.Command(ctx, argv[0], argv[1:]...))
}

// commandRun runs a step that may prompt, such as sudo, with the terminal.
func commandRun(ctx context.Context, argv []string) error {
	return process.RunForeground(ctx, argv)
}

func startInhibitor(ctx context.Context, argv []string) (func(), <-chan struct{}, error) {
	cmd := process.Command(ctx, argv[0], argv[1:]...)
	if err := process.Start(cmd); err != nil {
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = process.Wait(ctx, cmd) // the exit status of an inhibitor carries no meaning
	}()
	stop := func() {
		_ = process.Signal(cmd, os.Kill) // already gone is fine
		<-exited
	}
	return stop, exited, nil
}

func spawnHolder() (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("find ax executable: %w", err)
	}
	cmd := exec.Command(self, "awake", "hold")
	if err := process.Detach(cmd); err != nil {
		return 0, fmt.Errorf("start keep-awake holder: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release() // the holder is meant to outlive this process
	return pid, nil
}

func killProcess(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	err = p.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// locked runs fn with the state lock held.
func (m *Manager) locked(ctx context.Context, fn func() error) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return fmt.Errorf("create keep-awake state directory: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	f, err := filelock.AcquireContext(ctx, filepath.Join(m.Dir, "awake.lock"))
	if err != nil {
		return fmt.Errorf("lock keep-awake state: %w", err)
	}
	defer f.Close()
	return fn()
}

func (m *Manager) holderRunning(r record) bool {
	return r.Holder > 0 && m.Alive(r.Holder) && m.Now().Sub(r.Heartbeat) < heartbeatStale*m.Interval
}

// Acquire registers owner and makes sure a holder is running.
func (m *Manager) Acquire(ctx context.Context, owner Owner, c Config) error {
	if len(c.Targets) == 0 {
		return failure.New("cannot keep the computer awake", "nothing to hold off was selected").Misuse().WithHint("--inhibit idle, or the setting awake.inhibit")
	}
	if !slices.Contains(Platforms(), m.Platform) {
		works := make([]string, len(Platforms()))
		for i, platform := range Platforms() {
			works[i] = string(platform)
		}
		return failure.Unsupported("keep the computer awake", string(m.Platform), works...)
	}
	return m.locked(ctx, func() error {
		r, err := m.load()
		if err != nil {
			return err
		}
		m.live(&r)
		now := m.Now()
		if owner.Since.IsZero() {
			owner.Since = now
		}
		for _, prior := range r.Owners {
			if prior.Name == owner.Name {
				owner.Since = prior.Since
				break
			}
		}
		if r.Policies == nil {
			r.Policies = map[string]Config{}
		}
		r.Policies[owner.Name] = c
		r.Owners = slices.DeleteFunc(r.Owners, func(o Owner) bool { return o.Name == owner.Name })
		r.Owners = append(r.Owners, owner)
		if r.Started.IsZero() || len(r.Owners) == 1 {
			r.Started = now
		}
		r.EmptySince = time.Time{}
		r.Config = c
		if m.Platform == PlatformDarwin && len(c.Targets) == 1 && c.Targets[0] == TargetLid {
			return failure.New("cannot hold off lid-close sleep", "macOS cannot automatically restore lid-close sleep after the holder exits").Wrapping(errors.ErrUnsupported).WithHint("ax awake on --inhibit idle")
		}
		plan := m.ownerPlan(ctx, &r, 0)
		if err := m.reconcileLid(ctx, &r, plan); err != nil {
			return err
		}
		if !m.holderRunning(r) {
			pid, err := m.Spawn()
			if err != nil {
				return err
			}
			// The new holder confirms or corrects this on its first pass; what
			// it is about to hold is what the caller should be told now.
			held := len(plan.Inhibitors) > 0 || plan.ExecState != 0 || r.LidApplied
			r.Holder, r.Heartbeat, r.Active = pid, now, held
		}
		return m.save(r)
	})
}

// Release removes one owner. The last owner leaving shuts down at once unless
// a linger is configured, in which case the holder finishes the job.
func (m *Manager) Release(ctx context.Context, name string) error {
	return m.locked(ctx, func() error {
		r, err := m.load()
		if err != nil {
			return err
		}
		m.live(&r)
		if c, ok := r.Policies[name]; ok {
			r.Config = c
			delete(r.Policies, name)
		}
		r.Owners = slices.DeleteFunc(r.Owners, func(o Owner) bool { return o.Name == name })
		if len(r.Owners) > 0 {
			plan := m.ownerPlan(ctx, &r, r.Holder)
			err := m.reconcileLid(ctx, &r, plan)
			return errors.Join(err, m.save(r))
		}
		if r.Config.Linger > 0 && m.holderRunning(r) {
			r.EmptySince = m.Now()
			return m.save(r)
		}
		return m.shutdown(ctx, r, false)
	})
}

// Status reports the hold without changing anything.
func (m *Manager) Status(ctx context.Context) (State, error) {
	r, err := m.load()
	if err != nil {
		return State{}, err
	}
	m.live(&r)
	targets := r.Targets
	notes := r.Notes
	if m.Platform == PlatformDarwin && r.OnBattery && contains(targets, TargetSleep) {
		// caffeinate -s only holds while on AC power, so on battery the target
		// is not held and is not reported as held.
		targets = slices.DeleteFunc(slices.Clone(targets), func(t Target) bool { return t == TargetSleep })
		notes = append(slices.Clone(notes), "sleep: not held on battery; caffeinate -s only works on AC power")
	}
	s := State{Targets: targets, Unsupported: r.Unsupported, Notes: notes, Owners: r.Owners, Paused: r.Paused, OnBattery: r.OnBattery}
	if legacyLid(r.Restore) {
		s.Pending = append(s.Pending, "previous lid override: identify the original Windows power plan before restoring its settings")
	} else {
		for _, step := range r.Restore {
			s.Pending = append(s.Pending, "system setting changed; ax awake off restores it, or run: "+joinArgs(step))
		}
	}
	for _, owner := range r.Owners {
		until := owner.Until
		if timeout := r.Policies[owner.Name].Timeout; timeout > 0 {
			hard := owner.Since.Add(timeout)
			if until.IsZero() || hard.Before(until) {
				until = hard
			}
		}
		if until.IsZero() {
			s.Until = time.Time{}
			break
		}
		if until.After(s.Until) {
			s.Until = until
		}
	}
	running := m.holderRunning(r)
	switch {
	case len(r.Owners) > 0 && !running:
		s.Paused = "holder not running; the next acquire restarts it"
	case running && r.Active:
		s.Held = true
	}
	return s, nil
}

func joinArgs(argv []string) string {
	text := ""
	for i, a := range argv {
		if i > 0 {
			text += " "
		}
		text += a
	}
	return text
}

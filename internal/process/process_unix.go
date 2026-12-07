//go:build unix

package process

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// group tracks one child's process group so a kill never lands on a group
// id that the leader's exit has freed for reuse.
type group struct {
	mu     sync.Mutex
	pgid   int
	reaped bool
}

var groups sync.Map // *exec.Cmd -> *group

// Signals lists the signals ax forwards to children.
func Signals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

func configureCancellation(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	dieWithParent(cmd.SysProcAttr)
}

func bindCancellation(cmd *exec.Cmd, g *group) {
	cmd.Cancel = func() error {
		g.mu.Lock()
		g.pgid = cmd.Process.Pid
		g.mu.Unlock()
		if err := g.signal(syscall.SIGTERM); err != nil {
			return err
		}
		time.AfterFunc(terminateGrace, func() { _ = g.signal(syscall.SIGKILL) }) // already-gone group is the goal
		return nil
	}
}

func (g *group) signal(sig syscall.Signal) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reaped {
		return os.ErrProcessDone
	}
	err := syscall.Kill(-g.pgid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

func signalTree(cmd *exec.Cmd, sig os.Signal) error {
	number, ok := sig.(syscall.Signal)
	if !ok {
		return cmd.Process.Signal(sig)
	}
	value, tracked := groups.Load(cmd)
	if !tracked && cmd.SysProcAttr == nil {
		return cmd.Process.Signal(sig) // not built by Command: no group of its own
	}
	if !tracked {
		return os.ErrProcessDone
	}
	return value.(*group).signal(number)
}

func start(cmd *exec.Cmd) error {
	var g group
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid && cmd.Cancel != nil {
		bindCancellation(cmd, &g)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		g.mu.Lock()
		g.pgid = cmd.Process.Pid
		g.mu.Unlock()
		groups.Store(cmd, &g)
	}
	return nil
}

// finish stops descendants the child left behind, as the Windows job does,
// and marks the group reaped so later signals cannot hit a reused id.
func finish(cmd *exec.Cmd) {
	value, ok := groups.LoadAndDelete(cmd)
	if !ok {
		return
	}
	g := value.(*group)
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.reaped {
		_ = syscall.Kill(-g.pgid, syscall.SIGKILL) // usually nothing is left; ESRCH is fine
		g.reaped = true
	}
}

// Detach starts cmd in a new session with no terminal, so it outlives the
// caller and a closed terminal. The caller must not Wait for it.
func Detach(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

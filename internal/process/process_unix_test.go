//go:build unix

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func waitDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// grandchild starts a background sleeper that ignores SIGTERM and prints its pid.
func grandchild(ctx context.Context) *exec.Cmd {
	return Command(ctx, "sh", "-c", "(trap '' TERM; sleep 30) & echo $!; wait")
}

func readPID(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 32)
	n, _ := out.Read(buf)
	pid, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil {
		t.Fatalf("grandchild pid %q: %v", buf[:n], err)
	}
	return pid
}

func TestCancelKillsDescendantsThatIgnoreTerm(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cmd := grandchild(ctx)
	pid := readPID(t, cmd)
	cancel()
	_ = Wait(ctx, cmd)
	waitDead(t, pid)
}

func TestFinishKillsDescendantsAfterNormalExit(t *testing.T) {
	cmd := Command(t.Context(), "sh", "-c", "sleep 30 & echo $!")
	pid := readPID(t, cmd)
	if err := Wait(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	waitDead(t, pid)
}

func TestSignalReachesTreeAndIsRefusedAfterReap(t *testing.T) {
	cmd := grandchild(t.Context())
	pid := readPID(t, cmd)
	if err := Signal(cmd, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = Wait(t.Context(), cmd)
	waitDead(t, pid)
	if err := Signal(cmd, syscall.SIGKILL); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("signal after reap = %v, want os.ErrProcessDone (pgid may be reused)", err)
	}
	if _, found := groups.Load(cmd); found {
		t.Fatal("signaling a reaped group registered its PID again")
	}
}

func TestForwardRelaysSignalToChild(t *testing.T) {
	cmd := Command(t.Context(), "sleep", "30")
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	stop := Forward(cmd, syscall.SIGUSR1)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	err := Wait(t.Context(), cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Fatalf("wait = %v, want child killed by the forwarded signal", err)
	}
}

func TestWaitDoesNotPanicForForeignCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	cmd := exec.Command("sleep", "30")
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	_ = Wait(ctx, cmd)
	waitDead(t, cmd.Process.Pid)
}

func TestSignalsIncludeHangup(t *testing.T) {
	for _, sig := range Signals() {
		if sig == syscall.SIGHUP {
			return
		}
	}
	t.Fatal("Signals() lacks SIGHUP: a closed terminal would orphan children")
}

func TestCancelEscalatesToKillForDirectChildIgnoringTerm(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cmd := Command(ctx, "sh", "-c", "trap '' TERM; echo ready; while :; do sleep 1; done")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	_, _ = out.Read(buf) // the trap is installed once "ready" is printed
	start := time.Now()
	cancel()
	err = Wait(ctx, cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("wait after cancel = %v, want an exit error", err)
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGKILL {
		t.Fatalf("exit = %v, want SIGKILL after the grace period", exit)
	}
	if took := time.Since(start); took < terminateGrace/2 {
		t.Fatalf("killed after %v, want a polite SIGTERM grace first", took)
	}
}

func TestCancelTerminatesPromptlyWhenChildHandlesTerm(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cmd := Command(ctx, "sleep", "30")
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	cancel()
	err := Wait(ctx, cmd)
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("wait after cancel = %v", err)
	}
	if status := exit.Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGTERM {
		t.Fatalf("exit = %v, want SIGTERM", exit)
	}
	if time.Since(start) > terminateGrace {
		t.Fatal("polite stop took the whole grace period")
	}
}

func TestCancelAfterExitIsDone(t *testing.T) {
	cmd := Command(t.Context(), "true")
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	if err := Wait(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if err := Signal(cmd, syscall.SIGTERM); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("signal after exit = %v, want os.ErrProcessDone", err)
	}
}

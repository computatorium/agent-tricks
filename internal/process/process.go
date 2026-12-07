package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"time"
)

// terminateGrace is how long a child's tree may react to a polite stop
// before it is killed.
const terminateGrace = 2 * time.Second

// Command builds a command that runs in its own process group (Unix) or job
// object (Windows), so cancelling it stops the whole tree.
func Command(ctx context.Context, binary string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = terminateGrace + 2*time.Second
	configureCancellation(cmd)
	return cmd
}

// RunForeground runs argv in this process's own group with the terminal
// attached, for a child that prompts, such as sudo. Command would start it in a
// new group, which is a background group to the terminal: the prompt then
// stops the child with SIGTTIN or SIGTTOU and it hangs. Its output goes to
// standard error so that it cannot mix into a command's results.
func RunForeground(ctx context.Context, argv []string) error {
	return RunForegroundEnv(ctx, argv, nil)
}

// RunForegroundEnv is RunForeground with env as the child's complete
// environment in the NAME=value form of os.Environ; nil inherits this
// process's.
func RunForegroundEnv(ctx context.Context, argv []string, env []string) error {
	if len(argv) == 0 {
		return errors.New("run command: no command given")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
	return cmd.Run()
}

// Signal sends sig to the whole tree of a command built by Command. On
// Windows no signal can be delivered to a job, so every signal ends the tree.
// It returns os.ErrProcessDone once the command has been reaped.
func Signal(cmd *exec.Cmd, sig os.Signal) error {
	if cmd.Process == nil {
		return errors.New("signal process tree: command not started")
	}
	return signalTree(cmd, sig)
}

// Forward relays the given signals (Signals() when none) received by this
// process to the command's tree until stop is called. Use it so Ctrl-C and a
// closed terminal reach children that run in their own group.
func Forward(cmd *exec.Cmd, sigs ...os.Signal) (stop func()) {
	if len(sigs) == 0 {
		sigs = Signals()
	}
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, sigs...)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-ch:
				_ = Signal(cmd, sig) // the child may already be gone; nothing to do then
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}

func Start(cmd *exec.Cmd) error { return start(cmd) }

func Wait(ctx context.Context, cmd *exec.Cmd) error {
	defer finish(cmd)
	stop := context.AfterFunc(ctx, func() { _ = cancelCommand(cmd) })
	defer stop()
	return cmd.Wait()
}

// cancelCommand also covers commands that were not built by Command, which
// have no Cancel function.
func cancelCommand(cmd *exec.Cmd) error {
	if cmd.Cancel != nil {
		return cmd.Cancel()
	}
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	return cmd.Process.Kill()
}

func Output(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	if cmd.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	var stdout bytes.Buffer
	var stderr stderrCapture
	cmd.Stdout = &stdout
	if cmd.Stderr == nil {
		cmd.Stderr = &stderr
	}
	if err := Start(cmd); err != nil {
		return nil, err
	}
	err := Wait(ctx, cmd)
	if exit, ok := err.(*exec.ExitError); ok && cmd.Stderr == &stderr {
		exit.Stderr = stderr.bytes()
	}
	if err == nil {
		err = ctx.Err()
	}
	return stdout.Bytes(), err
}

type stderrCapture struct {
	prefix, suffix []byte
	omitted        int
}

func (s *stderrCapture) Write(data []byte) (int, error) {
	const limit = 32 << 10
	n := len(data)
	if keep := min(n, limit-len(s.prefix)); keep > 0 {
		s.prefix = append(s.prefix, data[:keep]...)
		data = data[keep:]
	}
	if discard := len(s.suffix) + len(data) - limit; discard > 0 {
		fromSuffix := min(discard, len(s.suffix))
		s.suffix = s.suffix[:copy(s.suffix, s.suffix[fromSuffix:])]
		data = data[discard-fromSuffix:]
		s.omitted += discard
	}
	s.suffix = append(s.suffix, data...)
	return n, nil
}

func (s *stderrCapture) bytes() []byte {
	data := s.prefix
	if s.omitted > 0 {
		data = fmt.Appendf(data, "\n... omitting %d bytes ...\n", s.omitted)
	}
	return append(data, s.suffix...)
}

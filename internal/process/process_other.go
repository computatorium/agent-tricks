//go:build !unix && !windows

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// Signals lists the signals ax forwards to children.
func Signals() []os.Signal { return []os.Signal{os.Interrupt} }

func configureCancellation(*exec.Cmd) {}
func start(cmd *exec.Cmd) error       { return cmd.Start() }
func finish(*exec.Cmd)                {}

// signalTree signals the direct child only: this platform has no process
// groups ax can use, so grandchildren survive. The returned error wraps
// errors.ErrUnsupported to say so; the direct child was still signalled.
func signalTree(cmd *exec.Cmd, sig os.Signal) error {
	if err := cmd.Process.Signal(sig); err != nil {
		return err
	}
	return fmt.Errorf("signal process tree: only the direct child was signalled: %w", errors.ErrUnsupported)
}

// Detach is not available on this platform.
func Detach(*exec.Cmd) error {
	return fmt.Errorf("detach process: %w", errors.ErrUnsupported)
}

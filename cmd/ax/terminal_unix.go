//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"

	"agenttricks/internal/process"
)

// giveTerminal makes the child's process group the terminal's foreground
// group when ax is attached to a terminal. process.Command puts the child in
// its own group, and a background group that reads the terminal is stopped.
func giveTerminal(cmd *exec.Cmd) {
	fd := int(os.Stdin.Fd())
	if _, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ); err != nil || cmd.SysProcAttr == nil {
		return
	}
	cmd.SysProcAttr.Foreground = true
	cmd.SysProcAttr.Ctty = fd
}

// returnTerminal makes ax's own process group the foreground group again once a
// child that held the terminal has exited; otherwise the next read or write of
// the terminal by ax would stop it. SIGTTOU is ignored for the call because
// changing the foreground group from a background one raises it.
func returnTerminal() {
	fd := int(os.Stdin.Fd())
	if _, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ); err != nil {
		return
	}
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	// Best effort: when it fails the shell reclaims the terminal on exit.
	_ = unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, unix.Getpgrp())
}

// passthroughContext is the context a native child that owns the terminal runs under.
func passthroughContext(ctx context.Context) context.Context { return ctx }

// passthroughEnd forwards signals to the started child's group and returns the
// function that, once the child ends, gives the terminal back.
func passthroughEnd(cmd *exec.Cmd) func() {
	stop := process.Forward(cmd)
	return func() {
		stop()
		returnTerminal()
	}
}

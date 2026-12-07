//go:build linux

package process

import "syscall"

// dieWithParent makes the kernel kill the child when ax itself dies, even by
// SIGKILL, which no signal handler can answer.
func dieWithParent(attr *syscall.SysProcAttr) { attr.Pdeathsig = syscall.SIGKILL }

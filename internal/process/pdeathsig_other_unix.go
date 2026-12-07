//go:build unix && !linux

package process

import "syscall"

// dieWithParent is a no-op outside Linux. A child can outlive a SIGKILLed ax
// here. Forward handles SIGHUP, SIGINT and SIGTERM while ax is alive.
func dieWithParent(*syscall.SysProcAttr) {}

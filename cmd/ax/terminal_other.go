//go:build !unix

package main

import (
	"context"
	"os/exec"
)

// giveTerminal is not needed where children share the console.
func giveTerminal(*exec.Cmd) {}

// passthroughContext lets a native child that shares the console handle Ctrl-C
// itself. Ax is also interrupted and must wait: cancelling the context would
// end the child's whole job.
func passthroughContext(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// passthroughEnd has nothing to forward or return where the console is shared.
func passthroughEnd(*exec.Cmd) func() { return func() {} }

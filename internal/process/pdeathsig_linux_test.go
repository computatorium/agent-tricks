//go:build linux

package process

import (
	"syscall"
	"testing"
)

func TestChildDiesWithParent(t *testing.T) {
	cmd := Command(t.Context(), "sleep", "30")
	dieWithParent(cmd.SysProcAttr)
	if cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatalf("Pdeathsig = %v, want SIGKILL so a killed ax leaves no child", cmd.SysProcAttr.Pdeathsig)
	}
	if !cmd.SysProcAttr.Setpgid {
		t.Fatal("child lost its own process group")
	}
}

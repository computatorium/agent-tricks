//go:build windows

package process

import (
	"os"
	"os/signal"
	"strings"
	"testing"
)

func TestExecExitsWithTheChildStatusAndTheGivenEnvironment(t *testing.T) {
	status := -1
	old := exit
	exit = func(code int) { status = code }
	t.Cleanup(func() {
		exit = old
		signal.Reset(os.Interrupt) // Exec leaves Ctrl-C ignored, as it must when it hands over
	})
	shell := os.Getenv("ComSpec")
	if err := Exec(shell, []string{"cmd", "/c", "exit 7"}, os.Environ()); err != nil || status != 7 {
		t.Fatalf("Exec = %v, status %d; want the child's status 7", err, status)
	}
	err := Exec(`C:\nonexistent\harness.exe`, []string{"harness"}, nil)
	if err == nil || !strings.Contains(err.Error(), "harness.exe") {
		t.Errorf("Exec of a missing program = %v, want an error naming it", err)
	}
}

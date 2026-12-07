//go:build windows

package process

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsJobCancelsDescendants(t *testing.T) {
	if mode := os.Getenv("AX_TEST_JOB_ROLE"); mode != "" {
		switch mode {
		case "parent":
			child := exec.Command(os.Args[0], "-test.run=^TestWindowsJobCancelsDescendants$")
			child.Env = append(os.Environ(), "AX_TEST_JOB_ROLE=child")
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(os.Getenv("AX_TEST_JOB_PID_FILE"), []byte(strconv.Itoa(child.Process.Pid)), 0600); err != nil {
				t.Fatal(err)
			}
			_ = child.Wait()
		case "child":
			time.Sleep(30 * time.Second)
		}
		return
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	path := filepath.Join(t.TempDir(), "helper.pid")
	cmd := Command(ctx, os.Args[0], "-test.run=^TestWindowsJobCancelsDescendants$")
	cmd.Env = append(os.Environ(), "AX_TEST_JOB_ROLE=parent", "AX_TEST_JOB_PID_FILE="+path)
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- Wait(ctx, cmd) }()
	var pid int
	deadline := time.Now().Add(5 * time.Second)
	for pid == 0 && time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		if pid == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if pid == 0 {
		t.Fatal("job child never started")
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled process unexpectedly exited successfully")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parent outlived cancellation")
	}
	if state, err := windows.WaitForSingleObject(child, 3000); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatal(fmt.Errorf("child outlived cancellation: wait result %d, error %v", state, err))
	}
}

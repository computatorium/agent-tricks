//go:build windows

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRegisteredCommandCancellationEndsWindowsDescendants(t *testing.T) {
	const role = "AX_TEST_F3_COMMAND_ROLE"
	const pids = "AX_TEST_F3_COMMAND_PIDS"
	const run = "-test.run=^TestRegisteredCommandCancellationEndsWindowsDescendants$"
	switch os.Getenv(role) {
	case "helper":
		time.Sleep(30 * time.Second)
		return
	case "command":
		helper := exec.Command(os.Args[0], run)
		helper.Env = append(os.Environ(), role+"=helper")
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Getenv(pids), fmt.Appendf(nil, "%d %d\n", os.Getpid(), helper.Process.Pid), 0600); err != nil {
			t.Fatal(err)
		}
		_ = helper.Wait()
		return
	}

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "command.pid")
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	t.Setenv(role, "command")
	t.Setenv(pids, pidFile)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t.Context(), []string{"command", "add", "fixture", "--project", dir, "--", binary, run}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runCLI(ctx, []string{"command", "run", "fixture", "--project", dir}, io.Discard, io.Discard)
	}()
	var ids []string
	timeout := time.After(5 * time.Second)
	for len(ids) != 2 {
		select {
		case err := <-done:
			t.Fatalf("command stopped before launching its helper: %v", err)
		case <-timeout:
			t.Fatal("command and helper did not start")
		case <-time.After(10 * time.Millisecond):
			data, _ := os.ReadFile(pidFile)
			ids = strings.Fields(string(data))
		}
	}
	var handles []windows.Handle
	for _, id := range ids {
		pid, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		handles = append(handles, h)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled extension exited successfully")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command run blocked after cancellation")
	}
	for i, h := range handles {
		if state, err := windows.WaitForSingleObject(h, 3000); err != nil || state != windows.WAIT_OBJECT_0 {
			t.Fatalf("process %s survived cancellation: wait state %d, error %v", ids[i], state, err)
		}
	}
}

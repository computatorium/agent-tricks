//go:build windows

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type job struct {
	mu     sync.Mutex
	handle windows.Handle
}

var jobs sync.Map

// Signals lists the signals ax forwards to children.
func Signals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM} }

func configureCancellation(*exec.Cmd) {}

// signalTree ends the job: Windows cannot deliver a signal to a job's tree.
// So Forward turns Ctrl-C into a kill of the child and everything it started;
// a native passthrough child that wants to handle Ctrl-C itself must not be
// run under Forward (callers of passthrough should skip it on Windows).
func signalTree(cmd *exec.Cmd, _ os.Signal) error {
	value, ok := jobs.Load(cmd)
	if !ok {
		return cmd.Process.Kill()
	}
	return value.(*job).cancel()
}

// Detach starts cmd in its own process group with no console, so it outlives
// the caller. The caller must not Wait for it.
func Detach(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	return cmd.Start()
}

func start(cmd *exec.Cmd) error {
	j := new(job)
	handle, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("create process job: %w", err)
	}
	j.handle = handle
	var limit windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limit.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limit)), uint32(unsafe.Sizeof(limit))); err != nil {
		windows.CloseHandle(handle)
		return fmt.Errorf("configure process job: %w", err)
	}
	attr := cmd.SysProcAttr
	if attr == nil {
		attr = new(syscall.SysProcAttr)
	}
	attrs := *attr
	attrs.CreationFlags |= windows.CREATE_SUSPENDED
	cmd.SysProcAttr = &attrs
	cmd.Cancel = j.cancel
	j.mu.Lock()
	err = cmd.Start()
	if err != nil {
		windows.CloseHandle(handle)
		j.handle = 0
		j.mu.Unlock()
		return err
	}
	// A suspended child cannot spawn helpers before it joins the job.
	err = joinJob(handle, uint32(cmd.Process.Pid))
	if err != nil {
		cmd.Process.Kill()
		windows.CloseHandle(handle)
		j.handle = 0
		j.mu.Unlock()
		cmd.Wait()
		return err
	}
	jobs.Store(cmd, j)
	j.mu.Unlock()
	return nil
}

func joinJob(job windows.Handle, pid uint32) error {
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("open suspended process %d: %w", pid, err)
	}
	defer windows.CloseHandle(p)
	if err := windows.AssignProcessToJobObject(job, p); err != nil {
		return fmt.Errorf("assign process %d to job: %w", pid, err)
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var thread windows.ThreadEntry32
	thread.Size = uint32(unsafe.Sizeof(thread))
	for err := windows.Thread32First(snapshot, &thread); err == nil; err = windows.Thread32Next(snapshot, &thread) {
		if thread.OwnerProcessID != pid {
			continue
		}
		h, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, thread.ThreadID)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		_, err = windows.ResumeThread(h)
		return err
	}
	return fmt.Errorf("no initial thread for suspended process %d", pid)
}

func (j *job) cancel() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return os.ErrProcessDone
	}
	err := windows.TerminateJobObject(j.handle, 1)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return os.ErrProcessDone
	}
	return err
}

func finish(cmd *exec.Cmd) {
	if value, ok := jobs.LoadAndDelete(cmd); ok {
		j := value.(*job)
		j.mu.Lock()
		windows.CloseHandle(j.handle)
		j.handle = 0
		j.mu.Unlock()
	}
}

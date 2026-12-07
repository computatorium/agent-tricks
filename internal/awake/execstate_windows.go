//go:build windows

package awake

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

func uintptrOf[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }

// setExecState sets the calling thread's execution state. The holder keeps
// one locked thread for this, and Windows clears the state when it exits.
func setExecState(flags uint32) error {
	if r, _, err := setThreadExecutionState.Call(uintptr(flags)); r == 0 {
		return fmt.Errorf("set thread execution state: %w", err)
	}
	return nil
}

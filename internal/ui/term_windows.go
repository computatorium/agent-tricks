//go:build windows

package ui

import (
	"os"
	"sync"

	"golang.org/x/sys/windows"
)

var (
	restoreMu sync.Mutex
	restores  []func()
)

// Restore puts back the console modes that queryTerminal changed, so the shell
// that started ax is not left in virtual-terminal mode. Call it before exiting.
func Restore() {
	restoreMu.Lock()
	defer restoreMu.Unlock()
	for _, restore := range restores {
		restore()
	}
	restores = nil
}

// queryTerminal enables virtual-terminal processing, which makes the console
// understand escape sequences. A console that refuses it is a legacy console
// and gets plain ASCII.
func queryTerminal(file *os.File) terminalInfo {
	handle := windows.Handle(file.Fd())
	var mode uint32
	if windows.GetConsoleMode(handle, &mode) != nil {
		return terminalInfo{}
	}
	info := terminalInfo{terminal: true}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		info.ansi = true
	} else if windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil {
		info.ansi = true
		restoreMu.Lock()
		// Best effort: a console that refuses the old mode is closing anyway.
		restores = append(restores, func() { _ = windows.SetConsoleMode(handle, mode) })
		restoreMu.Unlock()
	}
	var screen windows.ConsoleScreenBufferInfo
	if windows.GetConsoleScreenBufferInfo(handle, &screen) == nil {
		info.width = int(screen.Window.Right-screen.Window.Left) + 1
	}
	return info
}

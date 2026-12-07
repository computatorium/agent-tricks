//go:build unix

package ui

import (
	"os"

	"golang.org/x/sys/unix"
)

// queryTerminal asks the kernel instead of guessing from the file mode, so a
// character device such as /dev/null is not mistaken for a terminal.
func queryTerminal(file *os.File) terminalInfo {
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return terminalInfo{}
	}
	return terminalInfo{terminal: true, ansi: true, width: int(size.Col)}
}

// Restore undoes terminal changes made while detecting; Unix makes none.
func Restore() {}

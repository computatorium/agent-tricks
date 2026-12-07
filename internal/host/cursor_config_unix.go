//go:build unix

package host

import (
	"os"
	"syscall"
)

func openCursorConfig(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

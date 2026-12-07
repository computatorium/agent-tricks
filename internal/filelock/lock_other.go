//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package filelock

import (
	"errors"
	"os"
)

const lockingSupported = false

func tryLock(*os.File) (bool, error) {
	return false, errors.ErrUnsupported
}

func openRemovableLock(path string) (*os.File, error) { return openOrdinaryLock(path) }

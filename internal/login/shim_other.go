//go:build !unix && !windows

package login

import (
	"errors"
	"fmt"
	"os"
)

// makeShim is not available on this platform.
func makeShim(exe, path string) error {
	return fmt.Errorf("link %s to %s: %w", path, exe, errors.ErrUnsupported)
}

// shimCurrent is never true here: no launcher can exist.
func shimCurrent(string, string) bool { return false }

// runnable reports whether info is a regular file.
func runnable(info os.FileInfo) bool { return info.Mode().IsRegular() }

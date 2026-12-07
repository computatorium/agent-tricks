//go:build !unix && !windows

package process

import (
	"errors"
	"fmt"
)

// Exec is not available on this platform.
func Exec(binary string, argv []string, env []string) error {
	return fmt.Errorf("start %s: replacing this process: %w", binary, errors.ErrUnsupported)
}

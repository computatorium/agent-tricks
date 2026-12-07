//go:build unix

package process

import (
	"fmt"
	"syscall"
)

// Exec hands this process over to binary, which keeps the terminal, the
// process id and the signals. It is the one explicit exception to the
// deadline rule: an interactive harness session has no end ax could set, so
// there is nothing to bound. argv is the whole argument vector, argv[0]
// included; env is the complete environment. On success it does not return.
func Exec(binary string, argv []string, env []string) error {
	if err := syscall.Exec(binary, argv, env); err != nil {
		return fmt.Errorf("start %s: %w", binary, err)
	}
	return nil
}

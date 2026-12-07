//go:build windows

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
)

// exit ends this process with the child's status; tests replace it.
var exit = os.Exit

// Exec runs binary in place of this process, as far as Windows allows: the
// child inherits the console, Ctrl-C is left to the child alone, and this
// process exits with the child's status. It is the one explicit exception to
// the deadline rule, because an interactive harness session has no end ax
// could set. argv is the whole argument vector, argv[0] included; env is the
// complete environment. On success it does not return.
func Exec(binary string, argv []string, env []string) error {
	if len(argv) == 0 {
		return fmt.Errorf("start %s: no argument vector", binary)
	}
	cmd := exec.Command(binary, argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The console delivers Ctrl-C to both processes; ax must outlive the
	// child's own handling of it so the status it reports is the child's.
	signal.Ignore(os.Interrupt)
	err := cmd.Run()
	var failed *exec.ExitError
	switch {
	case err == nil:
		exit(0)
	case errors.As(err, &failed):
		exit(failed.ExitCode())
	default:
		signal.Reset(os.Interrupt)
		return fmt.Errorf("start %s: %w", binary, err)
	}
	return nil
}

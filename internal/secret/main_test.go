package secret

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"agenttricks/internal/testenv"
)

const (
	exitVariable   = "AX_SECRET_TEST_EXIT"
	stderrVariable = "AX_SECRET_TEST_STDERR"
)

// TestMain confines the tests to a temporary directory. Run again with
// exitVariable set, the test binary only exits with that status, so tests
// get a real *exec.ExitError without any system command.
func TestMain(m *testing.M) {
	if code := os.Getenv(exitVariable); code != "" {
		status, _ := strconv.Atoi(code) // the parent test wrote a number
		fmt.Fprint(os.Stderr, os.Getenv(stderrVariable))
		os.Exit(status)
	}
	testenv.Main(m)
}

// exitError is what a store command that exited with status and wrote
// stderr returns through process.Output.
func exitError(t *testing.T, status int, stderr string) error {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), exitVariable+"="+strconv.Itoa(status), stderrVariable+"="+stderr)
	var captured bytes.Buffer
	cmd.Stderr = &captured
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("helper exit: %v", err)
	}
	exit.Stderr = captured.Bytes()
	return exit
}

// call is one command a recording runner saw.
type call struct {
	argv  []string
	stdin []byte
}

// recorder is a Runner that records every command, answers from reply and
// fails the test if the sentinel secret ever appears in an argument.
type recorder struct {
	t     *testing.T
	calls []call
	reply func(argv []string, stdin []byte) ([]byte, error)
}

const sentinel = "sk-ant-oat01-SENTINEL-must-never-leak"

func (r *recorder) run(_ context.Context, argv []string, stdin []byte) ([]byte, error) {
	for _, arg := range argv {
		if strings.Contains(arg, sentinel) || strings.Contains(arg, fmt.Sprintf("%x", sentinel)) {
			r.t.Errorf("the secret is in argv: %q", argv)
		}
	}
	r.calls = append(r.calls, call{append([]string(nil), argv...), bytes.Clone(stdin)})
	if r.reply == nil {
		return nil, nil
	}
	return r.reply(argv, stdin)
}

// noLeak fails when err's text holds the secret in any encoding.
func noLeak(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	text := fmt.Sprintf("%v %+v", err, err)
	if strings.Contains(text, sentinel) || strings.Contains(text, fmt.Sprintf("%x", sentinel)) {
		t.Errorf("error leaks the secret: %s", text)
	}
}

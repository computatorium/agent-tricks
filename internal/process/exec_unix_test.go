//go:build unix

package process

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// execHelperVariable makes the test binary replace itself instead of testing.
const execHelperVariable = "AX_TEST_EXEC_HELPER"

func TestExecHelperProcess(t *testing.T) {
	if os.Getenv(execHelperVariable) == "" {
		t.Skip("runs only as the child of TestExecReplacesTheProcess")
	}
	err := Exec("/bin/sh", []string{"harness", "-c", `echo "$0 $EXEC_MARK"; exit 7`, "arg"}, []string{"EXEC_MARK=env-given"})
	t.Fatalf("Exec returned %v", err)
}

func TestExecReplacesTheProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestExecHelperProcess$")
	cmd.Env = append(os.Environ(), execHelperVariable+"=1")
	out, err := cmd.Output()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 7 {
		t.Fatalf("exit = %v, want status 7 from the replaced process", err)
	}
	if got := strings.TrimSpace(string(out)); got != "arg env-given" {
		t.Errorf("output = %q, want the argument and the given environment", got)
	}
}

func TestExecReportsAMissingProgram(t *testing.T) {
	err := Exec("/nonexistent/harness", []string{"harness"}, nil)
	if !errors.Is(err, syscall.ENOENT) || !strings.Contains(err.Error(), "/nonexistent/harness") {
		t.Fatalf("Exec = %v, want ENOENT naming the program", err)
	}
}

func TestRunForegroundEnvGivesTheChildExactlyTheEnvironment(t *testing.T) {
	check := []string{"sh", "-c", `test "$MARK" = given && test -z "$HOME"`}
	if err := RunForegroundEnv(t.Context(), check, []string{"MARK=given", "PATH=" + os.Getenv("PATH")}); err != nil {
		t.Errorf("child did not get the environment it was given: %v", err)
	}
	if err := RunForegroundEnv(t.Context(), check, []string{"MARK=other", "PATH=" + os.Getenv("PATH")}); err == nil {
		t.Error("a different value passed the check")
	}
	if err := RunForegroundEnv(t.Context(), nil, nil); err == nil {
		t.Error("an empty command was accepted")
	}
}

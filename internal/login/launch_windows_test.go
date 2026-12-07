package login

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"agenttricks/internal/process"
)

func TestWindowsBatchLaunch(t *testing.T) {
	switch os.Getenv("AX_TEST_BATCH_STAGE") {
	case "capture":
		received := append([]string{os.Getenv("PI_CODING_AGENT_DIR")}, os.Args[slices.Index(os.Args, "--")+1:]...)
		data, err := json.Marshal(received)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Getenv("AX_TEST_BATCH_RESULT"), data, 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(7)
	case "launch":
		dir := os.Getenv("AX_TEST_BATCH_DIR")
		launch, err := PrepareLaunch(Options{Home: dir, StateDir: filepath.Join(dir, "state"), ConfigDir: filepath.Join(dir, "config"), ShimDir: filepath.Join(dir, "shims")}, LaunchRequest{
			Invocation: Invocation{Harness: "pi"}, Environ: os.Environ(), Args: os.Args[slices.Index(os.Args, "--")+1:],
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := process.Exec(launch.Binary, launch.Argv, launch.Env); err != nil {
			t.Fatal(err)
		}
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, extension := range []string{".cmd", ".bat"} {
		t.Run(extension, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "wrapper with spaces")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			script := "@echo off\r\nsetlocal DisableDelayedExpansion\r\nset AX_TEST_BATCH_STAGE=capture\r\n\"%AX_TEST_BATCH_EXE%\" -test.run=^TestWindowsBatchLaunch$ -- %*\r\nexit /b %errorlevel%\r\n"
			if err := os.WriteFile(filepath.Join(dir, "pi"+extension), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			result := filepath.Join(dir, "argv.json")
			account := filepath.Join(dir, "account")
			t.Setenv("AX_TEST_BATCH_STAGE", "launch")
			t.Setenv("AX_TEST_BATCH_EXE", self)
			t.Setenv("AX_TEST_BATCH_DIR", dir)
			t.Setenv("AX_TEST_BATCH_RESULT", result)
			t.Setenv("PI_CODING_AGENT_DIR", account)
			t.Setenv("PATH", dir)
			t.Setenv("PATHEXT", extension)
			args := []string{"", "two words", `quote"inside`, "100%", "hello!", "a&b"}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, self, append([]string{"-test.run=^TestWindowsBatchLaunch$", "--"}, args...)...)
			out, err := cmd.CombinedOutput()
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != 7 {
				t.Fatalf("wrapper exit: %v; %s", err, out)
			}
			data, err := os.ReadFile(result)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, append([]string{account}, args...)) {
				t.Fatalf("wrapper received %q", got)
			}
		})
	}
}

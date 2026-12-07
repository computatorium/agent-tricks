//go:build unix

package awake

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// sudo prompts on the terminal; started in a new process group it would be a
// background job and hang, so foreground steps stay in the caller's group.
func TestForegroundStepsRunInTheCallersProcessGroup(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pgid")
	if err := commandRun(t.Context(), []string{"sh", "-c", "ps -o pgid= -p $$ > " + out}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(data)), strconv.Itoa(syscall.Getpgrp()); got != want {
		t.Errorf("step ran in process group %s, want ours (%s)", got, want)
	}
}

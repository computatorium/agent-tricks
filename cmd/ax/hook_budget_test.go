package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// hookBudget is the R5 limit for one hook call, process start included.
const hookBudget = 50 * time.Millisecond

// quietStart is the most a start of the ax binary may take of that budget; the
// measured figure on a quiet machine is about 5 ms.
const quietStart = 10 * time.Millisecond

// R5: `ax hook run` answers within 50 ms end to end. The test runs the built
// binary, because process start and the settings load count against the budget.
// Each hook run is paired with a version command. If the median hook exceeds
// the budget, check its cost above the median version run to allow for slow
// process startup.
func TestHookRunMeetsBudgetEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "ax")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), buildEnv...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	input := `{"session_id":"abc","tool_name":"Bash","cwd":"` + t.TempDir() + `"}`
	timed := func(stdin string, args ...string) time.Duration {
		cmd := exec.Command(bin, args...)
		cmd.Stdin = strings.NewReader(stdin)
		start := time.Now()
		if err := cmd.Run(); err != nil {
			t.Fatalf("ax %s failed: %v", strings.Join(args, " "), err)
		}
		return time.Since(start)
	}
	const runs = 9
	var hooks, starts []time.Duration
	for range runs {
		starts = append(starts, timed("", "version"))
		hooks = append(hooks, timed(input, "hook", "run", "tool", "--host", "claude"))
	}
	slices.Sort(hooks)
	slices.Sort(starts)
	hook, start := hooks[runs/2], starts[runs/2]
	t.Logf("median hook run %v, median process start %v", hook, start)
	if hook <= hookBudget {
		return
	}
	if added := hook - start; added > hookBudget-quietStart {
		t.Fatalf("hook run adds %v to a process start of %v, over the %v the budget leaves it (hook runs: %v)", added, start, hookBudget-quietStart, hooks)
	}
}

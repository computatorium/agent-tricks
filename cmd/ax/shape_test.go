package main

import (
	"bytes"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agenttricks/internal/failure"
)

// failed runs ax and returns what it wrote to standard output, what report
// printed on standard error, and the exit status.
func failed(t *testing.T, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, log bytes.Buffer
	err := runCLI(t.Context(), args, &out, &log)
	log.Reset() // progress and notes are not the message under test
	status = report(err, &log)
	return out.String(), log.String(), status
}

// R14, through the command line: each shared condition prints
// "ax: <what failed>: <cause>", a hint where there is a remedy, nothing on
// standard output, and exits 2 for a mistake in the call and 1 otherwise.
func TestMessagesHaveOneShapeThroughTheCommandLine(t *testing.T) {
	isolate(t)
	plain := t.TempDir() // not a git repository
	t.Chdir(plain)
	t.Setenv("AX_HOST", "codex")
	if err := runCLI(t.Context(), []string{"disable", "bench", "--user"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		args   []string
		first  string // the whole first line
		hint   string // the whole hint line, or "" for none
		status int
	}{
		{"unknown command", []string{"pln", "--", "task"}, `ax: unknown command "pln": no command, alias, shape or guide has that name`, "hint: ax plan is the nearest name; ax help lists them all", 2},
		{"unknown subcommand", []string{"notify", "stats"}, `ax: unknown subcommand "stats" of ax notify: it has status, on, off, test, send`, "hint: ax notify status", 2},
		{"unknown subcommand hides internal ones", []string{"awake", "holdd"}, `ax: unknown subcommand "holdd" of ax awake: it has status, on, off`, "hint: ax help awake", 2},
		{"unknown option", []string{"plan", "--jsn"}, "ax: unknown option --jsn for ax plan: the command does not take it", "hint: --json is the nearest option; ax help plan lists them all", 2},
		{"unknown value", []string{"config", "set", "output.mode", "fancy", "--user"}, `ax: unknown output.mode "fancy": the values are auto, rich, plain, json`, "", 2},
		{"missing value", []string{"plan", "--agents"}, "ax: missing value for --agents: it takes N", "hint: --agents N", 2},
		{"value for a switch", []string{"plan", "--json=yes"}, "ax: unexpected value for --json: it is a switch and takes none", "hint: --json", 2},
		{"missing argument", []string{"resume"}, "ax: cannot run ax resume: the arguments do not fit its syntax", "hint: ax resume RUN", 2},
		{"unknown setting", []string{"config", "get", "output.mod"}, `ax: unknown setting "output.mod": no setting has that name`, "hint: output.mode is the nearest; ax config keys lists them all", 2},
		{"feature switched off", []string{"bench"}, "ax: cannot run ax bench: bench is disabled", "hint: ax enable bench", 1},
		{"file missing", []string{"--project", filepath.Join(plain, "nowhere"), "paths"}, "ax: cannot use the project given with --project: " + filepath.Join(plain, "nowhere") + " does not exist", "", 1},
		{"json refused where there is none", []string{"history", "context", "x", "--json"}, "ax: cannot write JSON for ax history context: it has no JSON form", "hint: ax history context", 2},
	}
	shape := regexp.MustCompile(`^ax: [^:]+: .+$`)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stdout, stderr, status := failed(t, test.args...)
			lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n")
			if lines[0] != test.first {
				t.Errorf("first line:\n%s\nwant:\n%s", lines[0], test.first)
			}
			if !shape.MatchString(lines[0]) {
				t.Errorf("not `ax: <what failed>: <cause>`: %s", lines[0])
			}
			hint := ""
			if len(lines) > 1 {
				hint = lines[1]
			}
			if hint != test.hint || len(lines) > 2 {
				t.Errorf("after the first line: %q, want the hint %q", lines[1:], test.hint)
			}
			if status != test.status {
				t.Errorf("exit status %d, want %d", status, test.status)
			}
			if stdout != "" {
				t.Errorf("a failure wrote to standard output: %q", stdout)
			}
		})
	}
}

// A command's own failure, which carries no shape, is still printed in it.
func TestOwnFailuresAreNamedAfterTheCommand(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	stdout, stderr, status := failed(t, "apply", "no-such-run")
	if !strings.HasPrefix(stderr, "ax: ax apply failed: ") || status != failure.StatusFailed || stdout != "" {
		t.Errorf("stdout %q, stderr %q, status %d", stdout, stderr, status)
	}
	if strings.Contains(stderr, "no such file or directory") || strings.Contains(stderr, "*fs.PathError") {
		t.Errorf("a bare system error reached the user: %q", stderr)
	}
}

func TestSuccessPrintsNoMessageAndExitsZero(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	if stdout, stderr, status := failed(t, "version"); stderr != "" || status != 0 || !strings.HasPrefix(stdout, "ax ") {
		t.Errorf("stdout %q, stderr %q, status %d", stdout, stderr, status)
	}
}

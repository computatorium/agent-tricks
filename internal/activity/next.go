package activity

import (
	"path/filepath"
	"strings"
	"time"

	"agenttricks/internal/filelock"
)

// staleRunning is how long a run may go without an update before the reader
// takes it to be abandoned: an exported plan whose lead stopped reporting, or,
// where file locks are unavailable, a running run whose ax died.
const staleRunning = 2 * time.Hour

// place is where a run's project stands relative to the project ax runs in.
type place struct {
	here bool // the run's state lives in the current project's state directory
	gone bool // the run's project directory no longer exists
}

// RunLock is the lock a run's ax process holds while it executes, under the
// project's state directory. The workflow takes it and the reader probes it.
func RunLock(projectState, id string) string { return filepath.Join(projectState, id, "run.lock") }

// active reports whether someone works on the run now. For a running run its
// lock decides, with the last update as a fallback when the lock probe fails.
// Exported plans use the last update and reported progress.
func active(r Run, projectState string, now time.Time) bool {
	fresh := now.Sub(r.Updated) <= staleRunning
	switch r.State {
	case RunRunning:
		held, err := filelock.Held(RunLock(projectState, r.ID))
		if err != nil {
			return fresh
		}
		return held
	case RunExported:
		return fresh && r.Steps.Done < r.Steps.Total
	}
	return false
}

// nextCommand suggests resume for an inactive native run and progress for an
// unfinished export. It omits commands whose project is gone or cannot be
// identified.
func nextCommand(r Run, at place, goos string) string {
	var command string
	switch {
	case at.gone:
		return ""
	case r.State == RunInterrupted, r.State == RunStopped, r.State == RunRunning && !r.Active:
		command = "ax resume " + r.ID
	case r.State == RunExported && r.Steps.Done < r.Steps.Total:
		command = "ax progress " + r.ID
	default:
		return ""
	}
	if at.here {
		return command
	}
	if r.Project == "" {
		return "" // state from an older ax that did not record its project
	}
	return command + " --project " + quoteArg(r.Project, goos)
}

// quoteArg keeps a path one argument when the command is pasted into a shell:
// single quotes on POSIX shells, where nothing inside them is special, and
// double quotes on Windows, whose paths cannot hold a double quote.
func quoteArg(path, goos string) string {
	if strings.IndexFunc(path, unsafeInShell) < 0 {
		return path
	}
	if goos == "windows" {
		return `"` + path + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func unsafeInShell(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	}
	return !strings.ContainsRune("_./-", r)
}

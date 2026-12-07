package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/process"
)

func ValidateChecks(checks []string) error {
	for _, text := range checks {
		if _, err := checkArgs(text); err != nil {
			return err
		}
	}
	return nil
}

var checkShellExpansion = regexp.MustCompile(`\$[[:alnum:]_{$@#!?*-]|\\[[:space:]]|(^|[[:space:]])[#~]`)

func checkArgs(text string) ([]string, error) {
	var args []string
	if strings.HasPrefix(strings.TrimSpace(text), "[") {
		if err := json.Unmarshal([]byte(text), &args); err != nil {
			return nil, fmt.Errorf("invalid --check argument array: %w", err)
		}
	} else {
		if strings.ContainsAny(text, "&|;<>()[{}]*?`'\"\r\n") || checkShellExpansion.MatchString(text) {
			return nil, fmt.Errorf("ambiguous --check syntax in %q. Use repeated --check flags for separate commands or a JSON argv array for literal arguments", text)
		}
		args = strings.Fields(text)
	}
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return nil, fmt.Errorf("acceptance check needs an executable")
	}
	for _, arg := range args {
		if strings.ContainsRune(arg, 0) {
			return nil, fmt.Errorf("acceptance check contains a null byte")
		}
	}
	return args, nil
}

func verify(ctx context.Context, dir string, checks []string, log io.Writer) ([]string, error) {
	var passed []string
	for _, text := range checks {
		args, err := checkArgs(text)
		if err != nil {
			return passed, err
		}
		fmt.Fprintln(log, "check", text)
		run, cancel := context.WithTimeout(ctx, checkTimeout)
		e := runCheck(run, dir, args, log)
		timedOut := errors.Is(run.Err(), context.DeadlineExceeded)
		cancel()
		if ctx.Err() != nil {
			return passed, ctx.Err()
		}
		if timedOut {
			e = fmt.Errorf("timed out after %s", checkTimeout)
		}
		if e != nil {
			return passed, fmt.Errorf("check %q failed: %w", text, e)
		}
		passed = append(passed, text)
	}
	return passed, nil
}

// checkTimeout bounds one acceptance check.
var checkTimeout = 30 * time.Minute

func runCheck(ctx context.Context, dir string, args []string, log io.Writer) error {
	cmd := process.Command(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Stdout = log
	cmd.Stderr = log
	if err := process.Start(cmd); err != nil {
		return err
	}
	return process.Wait(ctx, cmd)
}

func checkCandidate(ctx context.Context, candidate, parent, subdir string, checks []string, log io.Writer) ([]string, string, error) {
	dir, e := os.MkdirTemp(parent, "checks-*")
	if e != nil {
		return nil, "", e
	}
	defer os.RemoveAll(dir)
	if _, e = clone(ctx, candidate, dir, true); e != nil {
		return nil, "", e
	}
	var tail tailBuffer
	passed, e := verify(ctx, filepath.Join(dir, subdir), checks, io.MultiWriter(log, &tail))
	status := "passed"
	if e != nil {
		status = e.Error()
	}
	return passed, fmt.Sprintf("Checks at this candidate: %s\n%s", status, tail.data), e
}

type tailBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (t *tailBuffer) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	const limit = 4096
	n := len(b)
	if n >= limit {
		t.data = append(t.data[:0], b[n-limit:]...)
	} else {
		if extra := len(t.data) + n - limit; extra > 0 {
			t.data = append(t.data[:0], t.data[extra:]...)
		}
		t.data = append(t.data, b...)
	}
	return n, nil
}

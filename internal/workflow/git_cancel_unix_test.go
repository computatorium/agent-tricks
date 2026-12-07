//go:build unix

package workflow

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApplyCancellationReleasesPreparedRefLocks(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	_, opts := workflowFixture(t)
	dir := opts.Dir
	base, err := revision(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	workflowGit(t, dir, "commit", "-qm", "other", "--allow-empty")
	other, err := revision(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	workflowGit(t, dir, "reset", "--hard", base)

	t.Run("staging", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		err := withPinnedHEAD(ctx, dir, base, func() error {
			cancel()
			return ctx.Err()
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled transaction: %v", err)
		}
		workflowGit(t, dir, "update-ref", "HEAD", other, base)
		workflowGit(t, dir, "reset", "--hard", base)
	})

	t.Run("preparing", func(t *testing.T) {
		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		marker := filepath.Join(bin, "prepared")
		resume := filepath.Join(bin, "forward-prepare-ack")
		t.Setenv("AX_TEST_PREPARED", marker)
		t.Setenv("AX_TEST_ACK", resume)
		const wrapper = `#!/bin/sh
for arg do
    if [ "$arg" = "--stdin" ]; then
        git_program="$AX_TEST_REAL_GIT"
        "$git_program" "$@" | while IFS= read -r line; do
            if [ "$line" = "prepare: ok" ]; then
                printf 'locked\n' > "$AX_TEST_PREPARED"
                while [ ! -f "$AX_TEST_ACK" ]; do /bin/sleep 0.01; done
            fi
            printf '%s\n' "$line"
        done
        exit $?
    fi
done
exec "$AX_TEST_REAL_GIT" "$@"
`
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AX_TEST_REAL_GIT", realGit)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- withPinnedHEAD(ctx, dir, base, func() error {
				return errors.New("staging must not run after cancellation in prepare")
			})
		}()
		t.Cleanup(func() { _ = os.WriteFile(resume, nil, 0600) })
		deadline := time.After(5 * time.Second)
		for {
			if _, err := os.Stat(marker); err == nil {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("Git exited before holding the prepared locks: %v", err)
			case <-deadline:
				t.Fatal("Git never prepared the ref update")
			case <-time.After(5 * time.Millisecond):
			}
		}
		if _, err := git(t.Context(), dir, nil, "update-ref", "HEAD", other, base); err == nil {
			t.Fatal("prepared Git transaction did not hold HEAD")
		}
		headLock := filepath.Join(dir, ".git", "HEAD.lock")
		if _, err := os.Stat(headLock); err != nil {
			t.Fatalf("Git has no prepared HEAD lock: %v", err)
		}
		cancel()
		releaseDeadline := time.After(5 * time.Second)
		for {
			if _, err := os.Stat(headLock); errors.Is(err, os.ErrNotExist) {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("prepared transaction exited without clearing HEAD lock: %v", err)
			case <-releaseDeadline:
				t.Fatal("Git kept its prepared HEAD lock after cancellation")
			case <-time.After(5 * time.Millisecond):
			}
		}
		if err := os.WriteFile(resume, nil, 0600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled transaction: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("transaction did not stop after cancellation")
		}
		workflowGit(t, dir, "update-ref", "HEAD", other, base)
		if head, err := revision(t.Context(), dir); err != nil || head != other {
			t.Fatalf("HEAD after next ref update = %q, %v", head, err)
		}
	})
}

func TestRegisteredCheckRejectsShellSyntaxBeforeExecution(t *testing.T) {
	_, opts := workflowFixture(t)
	const compound = "true && false"
	var log strings.Builder
	passed, err := verify(t.Context(), opts.Dir, []string{compound}, &log)
	if err == nil || !strings.Contains(err.Error(), "repeated --check") ||
		!strings.Contains(err.Error(), "JSON argv array") || len(passed) != 0 || log.Len() != 0 {
		t.Fatalf("check recorded %q with output %q and error %v", passed, log.String(), err)
	}
	check := `["true", "&&", "false"]`
	passed, err = verify(t.Context(), opts.Dir, []string{check}, &log)
	if err != nil || len(passed) != 1 || passed[0] != check {
		t.Fatalf("explicit literal argv recorded %q with error %v", passed, err)
	}
	checks := []string{"true", "false"}
	passed, err = verify(t.Context(), opts.Dir, checks, &log)
	if err == nil || len(passed) != 1 || passed[0] != checks[0] {
		t.Fatalf("repeat checks recorded %q with error %v", passed, err)
	}
}

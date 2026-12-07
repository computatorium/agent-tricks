package workflow

import (
	"agenttricks/internal/failure"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agenttricks/internal/process"
)

func checkGitEnv() error {
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_QUARANTINE_PATH", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"} {
		if os.Getenv(key) != "" {
			return fmt.Errorf("unset %s before starting an isolated Git operation", key)
		}
	}
	return nil
}
func git(ctx context.Context, dir string, input []byte, args ...string) ([]byte, error) {
	if e := checkGitEnv(); e != nil {
		return nil, e
	}
	run, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	out, err := gitOutput(run, gitCommand(run, dir, args...), input, args[0])
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("git %s timed out after %s", args[0], gitTimeout)
	}
	return out, err
}

// gitTimeout bounds one Git command so a stuck clone or filter cannot hang a
// run forever.
var gitTimeout = 10 * time.Minute

func gitOutput(ctx context.Context, c *exec.Cmd, input []byte, operation string) ([]byte, error) {
	c.Stdin = bytes.NewReader(input)
	var msg tailBuffer
	c.Stderr = &msg
	data, err := process.Output(ctx, c)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("git %s: %s (%w)", operation, strings.TrimSpace(string(msg.data)), err)
	}
	return data, nil
}
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	argv := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "commit.gpgSign=false", "-c", "user.name=ax", "-c", "user.email=ax@localhost", "-c", "protocol.file.allow=always", "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "-c", "core.fsmonitor=false"}
	c := process.Command(ctx, "git", append(argv, args...)...)
	c.Dir = dir
	return c
}

func repositoryRoot(ctx context.Context, dir string) (string, error) {
	root, err := git(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil && strings.Contains(err.Error(), "not a git repository") {
		return "", failure.NotGitRepository("give each writer its own checkout", dir).Wrapping(err)
	}
	return strings.TrimSuffix(string(root), "\n"), err
}

func revision(ctx context.Context, dir string) (string, error) {
	b, e := git(ctx, dir, nil, "rev-parse", "HEAD")
	return strings.TrimSpace(string(b)), e
}
func clone(ctx context.Context, project, path string, shareObjects bool, excluded ...string) (string, error) {
	project, err := repositoryRoot(ctx, project)
	if err != nil {
		return "", err
	}
	args := []string{"status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none"}
	if len(excluded) > 0 && excluded[0] != "" {
		args = append(args, "--", ":(top)", ":(exclude,top,literal)"+excluded[0])
	}
	status, err := git(ctx, project, nil, args...)
	if err != nil {
		return "", err
	}
	if len(status) != 0 {
		return "", errors.New("patch runs need a clean committed worktree; commit the intended input or use --read-only")
	}
	base, err := cloneHead(ctx, project, path, shareObjects)
	if err != nil {
		return "", err
	}
	private := ""
	if len(excluded) > 0 {
		private = excluded[0]
	}
	return base, checkoutSubmodules(ctx, project, path, private)
}

func cloneHead(ctx context.Context, project, path string, shareObjects bool) (string, error) {
	base, err := revision(ctx, project)
	if err != nil {
		return "", err
	}
	mode := "--no-local"
	if shareObjects {
		mode = "--shared"
	}
	if _, err = git(ctx, project, nil, "clone", "--quiet", mode, "--no-checkout", "--", project, path); err != nil {
		return "", err
	}
	_, err = git(ctx, path, nil, "checkout", "--quiet", "--detach", base)
	return base, err
}
func diff(ctx context.Context, dir, base string) ([]byte, error) {
	if err := scrubRepositoryConfig(ctx, dir); err != nil {
		return nil, err
	}
	return stagePatch(ctx, dir, base)
}

func stagePatch(ctx context.Context, dir, base string) ([]byte, error) {
	if _, err := git(ctx, dir, nil, "add", "-A"); err != nil {
		return nil, err
	}
	return stagedDiff(ctx, dir, base)
}

func stagedDiff(ctx context.Context, dir, base string) ([]byte, error) {
	return git(ctx, dir, nil, "diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", base, "--")
}
func combine(ctx context.Context, dir string, patch []byte, id string) error {
	if len(patch) == 0 {
		return nil
	}
	if _, err := git(ctx, dir, patch, "apply", "--index", "--binary", "--whitespace=nowarn", "-"); err != nil {
		return fmt.Errorf("%s conflicts with the combined change: %w", id, err)
	}
	_, err := git(ctx, dir, nil, "commit", "--quiet", "-m", id)
	return err
}
func Apply(ctx context.Context, project, base, patch string) error {
	if base == "" || patch == "" {
		return errors.New("this run has no patch")
	}
	top, err := repositoryRoot(ctx, project)
	if err != nil {
		return err
	}
	objectID, err := git(ctx, top, nil, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil || strings.TrimSuffix(string(objectID), "\n") != base {
		return errors.New("invalid saved base revision")
	}
	// Hold Git's HEAD transaction open through the index and worktree update.
	// This also makes a concurrent branch switch or commit fail or wait for Git's locks.
	return withPinnedHEAD(ctx, top, base, func() error {
		_, err := git(ctx, top, nil, "apply", "--index", "--binary", "--whitespace=nowarn", "--", filepath.Clean(patch))
		return err
	})
}

func withPinnedHEAD(ctx context.Context, dir, base string, apply func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Git aborts the transaction on EOF. A process kill can strand the ref locks.
	// Bound native lock waits so the transaction can read EOF promptly.
	lockCtx := context.WithoutCancel(ctx)
	cmd := gitCommand(lockCtx, dir, "-c", "core.filesRefLockTimeout=100", "-c", "core.packedRefsTimeout=1000",
		"-c", "reftable.lockTimeout=100", "update-ref", "--stdin")
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var log tailBuffer
	cmd.Stderr = &log
	if err := process.Start(cmd); err != nil {
		return err
	}
	cancelPrepare := context.AfterFunc(ctx, func() { _ = input.Close() })
	reader := bufio.NewReader(output)
	prepare := func() error {
		if _, err := fmt.Fprintf(input, "start\nverify HEAD %s\nprepare\n", base); err != nil {
			return err
		}
		for _, want := range []string{"start: ok\n", "prepare: ok\n"} {
			line, err := reader.ReadString('\n')
			if err != nil {
				return err
			}
			if line != want {
				return fmt.Errorf("unexpected Git transaction reply %q", line)
			}
		}
		return nil
	}()
	cancelPrepare()
	if prepare != nil || ctx.Err() != nil {
		input.Close() // closing is how the transaction learns to stop; a close error adds nothing
		wait := process.Wait(lockCtx, cmd)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("could not pin HEAD at the saved base; inspect the saved patch: %s (%w)", strings.TrimSpace(string(log.data)), errors.Join(prepare, wait))
	}
	applyErr := apply()
	_, abortErr := io.WriteString(input, "abort\n")
	input.Close() // as above
	_, drainErr := io.Copy(io.Discard, reader)
	wait := process.Wait(lockCtx, cmd)
	return errors.Join(applyErr, abortErr, drainErr, wait)
}

// executableConfig matches repository settings that make Git run a program:
// content filters, an fsmonitor, an ssh or pager command, diff drivers and
// includes that could pull any of those in.
var executableConfig = regexp.MustCompile(`(?i)^(include\.|includeif\.|filter\..*\.(clean|smudge|process)$|core\.(fsmonitor|sshcommand|pager|editor|worktree)$|extensions\.worktreeconfig$|diff\..*\.(command|textconv)$)`)

// scrubRepositoryConfig removes executable settings from the clone's own
// config. An agent can write there, and ax runs Git on the clone outside the
// agent's sandbox with the user's privileges. Worktree configuration is
// a second way in: extensions.worktreeConfig makes Git read .git/config.worktree,
// and core.worktree points staging at another directory, so both go too. Filters configured by the
// user, such as Git LFS, live in the user's config and are untouched.
func scrubRepositoryConfig(ctx context.Context, dir string) error {
	gitDir := filepath.Join(dir, ".git")
	// Workers receive independent clones. A gitfile, symlink, or shared
	// metadata directory has no place here and can redirect a config write.
	for _, path := range []string{dir, gitDir} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("isolated checkout has no local Git directory at %s", path)
		}
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "commondir")); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("isolated checkout has redirected Git metadata at %s", gitDir)
	}
	config := filepath.Join(gitDir, "config")
	if info, err := os.Lstat(config); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("isolated checkout has no regular Git config at %s", config)
	}
	// Git ignores this file once the extension is unset below; removing it as
	// well keeps a later re-enable from picking up the agent's content.
	if err := os.Remove(filepath.Join(gitDir, "config.worktree")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove worktree config: %w", err)
	}
	out, err := git(ctx, dir, nil, "config", "--file", config, "--no-includes", "--null", "--name-only", "--list")
	if err != nil {
		return err
	}
	for key := range strings.SplitSeq(string(out), "\x00") {
		if key == "" || !executableConfig.MatchString(key) {
			continue
		}
		if _, err := git(ctx, dir, nil, "config", "--file", config, "--unset-all", key); err != nil {
			return err
		}
	}
	actual, err := git(ctx, dir, nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	local, err := filepath.EvalSymlinks(gitDir)
	if err != nil || filepath.Clean(strings.TrimSpace(string(actual))) != local {
		return fmt.Errorf("Git metadata no longer belongs to the isolated checkout at %s", dir)
	}
	return nil
}

// IsRepository reports whether dir is inside a git work tree.
func IsRepository(ctx context.Context, dir string) bool {
	_, err := repositoryRoot(ctx, dir)
	return err == nil
}

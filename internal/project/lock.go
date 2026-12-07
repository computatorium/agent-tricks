package project

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agenttricks/internal/filelock"
	"agenttricks/internal/process"
)

// projectLock is a held project lock. Closing it removes the lock file, so
// ax leaves no lock behind (R2); filelock re-checks the path after locking, so
// removing a held file cannot let a second process lock a new one.
type projectLock struct {
	*os.File
	root *os.Root
	path string
	// metadata is the root opened on the git directory, closed with the lock.
	metadata *os.Root
}

// Close removes the lock file, then releases the lock.
func (l *projectLock) Close() error {
	removeErr := l.root.Remove(l.path) // Unix: unlink first, so no waiter is left on a dead file
	err := l.File.Close()
	if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		removeErr = l.root.Remove(l.path) // Windows cannot remove an open file
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove lock file %s: %w", l.path, removeErr))
		}
	}
	if l.metadata != nil {
		l.metadata.Close()
	}
	return err
}

func lockProject(ctx context.Context, root *os.Root, name string) (*projectLock, error) {
	path := filepath.Join(".ax", name+".lock")
	if info, err := root.Lstat(".ax"); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("expected a directory at %s", filepath.Join(root.Name(), ".ax"))
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, err := root.Lstat(path); err == nil {
		// Continue to coordinate with older versions using an existing lock.
		return acquireIn(ctx, root, path, nil)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	gitDir, err := gitMetadataDir(ctx, root.Name())
	if err != nil {
		return nil, err
	}
	if gitDir != "" {
		return lockInGitDir(ctx, root, gitDir, name)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ensureProjectMetadata(root); err != nil {
		return nil, err
	}
	return acquireIn(ctx, root, path, nil)
}

func lockInGitDir(ctx context.Context, root *os.Root, gitDir, name string) (*projectLock, error) {
	project, err := filepath.EvalSymlinks(root.Name())
	if err != nil {
		return nil, err
	}
	project, err = filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	metadata, err := os.OpenRoot(gitDir)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(lockKey(project)))
	lock, err := acquireIn(ctx, metadata, fmt.Sprintf("ax-%x-%s.lock", digest[:16], name), metadata)
	if err != nil {
		metadata.Close()
	}
	return lock, err
}

func acquireIn(ctx context.Context, in *os.Root, path string, metadata *os.Root) (*projectLock, error) {
	f, err := filelock.AcquireRootContext(ctx, in, path)
	if err != nil {
		return nil, err
	}
	return &projectLock{File: f, root: in, path: path, metadata: metadata}, nil
}

// lockKey names a project path for its lock. Always folding case costs nothing
// on case-sensitive file systems (two projects differing only in case share a
// lock and merely take turns) and keeps two spellings of one directory on
// macOS and Windows, where the file system ignores case, on one lock.
func lockKey(path string) string { return strings.ToLower(path) }

// errNoRepository means a directory is outside any git repository, or git is
// not installed.
var errNoRepository = errors.New("not in a git repository")

// gitLookup finds a directory's git metadata directory; tests replace it so
// they never run the real git.
var gitLookup = func(ctx context.Context, dir string) (string, error) {
	out, err := process.Output(ctx, process.Command(ctx, "git", "-C", dir, "rev-parse", "--absolute-git-dir"))
	var exit *exec.ExitError
	switch {
	case err == nil:
		return strings.TrimSuffix(string(out), "\n"), nil
	case errors.Is(err, exec.ErrNotFound):
		return "", errNoRepository
	case errors.As(err, &exit) && exit.ExitCode() == 128: // git's code for "not a git repository"
		return "", errNoRepository
	}
	return "", err
}

// gitMetadataDir returns the git directory of dir, or "" outside a
// repository. Any other failure is an error: quietly choosing another lock
// file would let two processes edit the same file.
func gitMetadataDir(ctx context.Context, dir string) (string, error) {
	lookup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	path, err := gitLookup(lookup, dir)
	switch {
	case err == nil:
		return path, nil
	case errors.Is(err, errNoRepository):
		return "", nil
	case ctx.Err() != nil:
		return "", ctx.Err()
	}
	return "", fmt.Errorf("find git directory of %s: %w", dir, err)
}

package workflow

import (
	"agenttricks/internal/dirs"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

func reviewWorkspace(ctx context.Context, source, parent, base string, shareObjects bool) (dir, note string, cleanup func(), err error) {
	head, e := revision(ctx, source)
	if e != nil {
		return source, "No Git revision is available. Review the supplied files and state that limit.", func() {}, nil
	}
	dir, e = os.MkdirTemp(parent, "review-*")
	if e != nil {
		return "", "", nil, e
	}
	tmp := dir
	cleanup = func() { os.RemoveAll(tmp) } // best effort: a leftover temp directory is harmless
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	base, e = captureReview(ctx, source, dir, head, base, shareObjects)
	if e != nil {
		return "", "", cleanup, e
	}
	patch, e := stagedDiff(ctx, dir, base)
	if e != nil {
		return "", "", cleanup, e
	}
	file, e := os.CreateTemp(dir, ".ax-review-*.diff")
	if e != nil {
		return "", "", cleanup, e
	}
	_, e = file.Write(patch)
	closed := file.Close()
	if e != nil {
		return "", "", cleanup, e
	}
	if closed != nil {
		return "", "", cleanup, closed
	}
	note = fmt.Sprintf("Base %s. Candidate HEAD %s with the captured working tree. Full patch file %s.\n%s", base, head, file.Name(), reviewDiff(patch))
	return dir, note, cleanup, nil
}

func captureReview(ctx context.Context, source, dir, head, base string, shareObjects bool, excluded ...string) (string, error) {
	top, e := repositoryRoot(ctx, source)
	if e != nil {
		return "", e
	}
	source = top
	captured, e := cloneHead(ctx, source, dir, shareObjects)
	if e != nil {
		return "", e
	}
	if captured != head {
		return "", errors.New("project HEAD changed while capturing review input")
	}
	changed, e := git(ctx, source, nil, "diff", "--no-renames", "--name-only", "-z", "HEAD", "--")
	if e != nil {
		return "", e
	}
	extra, e := git(ctx, source, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return "", e
	}
	if len(excluded) > 0 && excluded[0] != "" {
		extra = excludePaths(extra, excluded[0])
	}
	names := append(changed, extra...)
	links, e := stagedGitlinks(ctx, source)
	if e != nil {
		return "", e
	}
	if e = copyChanges(source, dir, names); e != nil {
		return "", e
	}
	if e = addPresent(ctx, dir, changed); e != nil {
		return "", e
	}
	if _, e = git(ctx, dir, nil, "add", "-A"); e != nil {
		return "", e
	}
	candidateLinks, e := stagedGitlinks(ctx, dir)
	if e != nil {
		return "", e
	}
	updates := gitlinkUpdates(links, candidateLinks, head)
	if len(updates) > 0 {
		if _, e = git(ctx, dir, updates, "update-index", "-z", "--index-info"); e != nil {
			return "", e
		}
	}
	private := ""
	if len(excluded) > 0 {
		private = excluded[0]
	}
	if err := checkoutSubmodules(ctx, source, dir, private); err != nil {
		return "", err
	}
	if base == "" {
		base = previousIfUnchanged(ctx, source, head, len(names) == 0 && len(updates) == 0)
	}
	return base, nil
}

func stagedGitlinks(ctx context.Context, dir string) (map[string]string, error) {
	raw, err := git(ctx, dir, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	links := make(map[string]string)
	for row := range bytes.SplitSeq(raw, []byte{0}) {
		fields, name, ok := strings.Cut(string(row), "\t")
		if !ok || !strings.HasPrefix(fields, "160000 ") {
			continue
		}
		object, index, ok := strings.Cut(strings.TrimPrefix(fields, "160000 "), " ")
		if ok && index == "0" {
			links[name] = object
		}
	}
	return links, nil
}

func sortedLinkNames(current, previous map[string]string) []string {
	names := make([]string, 0, len(current)+len(previous))
	for name := range current {
		names = append(names, name)
	}
	for name := range previous {
		if current[name] == "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func excludePaths(names []byte, excluded string) []byte {
	var kept bytes.Buffer
	for name := range bytes.SplitSeq(names, []byte{0}) {
		if len(name) > 0 && string(name) != excluded && !strings.HasPrefix(string(name), excluded+"/") {
			kept.Write(name)
			kept.WriteByte(0)
		}
	}
	return kept.Bytes()
}

func missingPath(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func copyChanges(from, to string, names []byte) error {
	src, e := os.OpenRoot(from)
	if e != nil {
		return e
	}
	defer src.Close()
	dst, e := os.OpenRoot(to)
	if e != nil {
		return e
	}
	defer dst.Close()
	for raw := range bytes.SplitSeq(names, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		name := string(raw)
		info, e := src.Lstat(name)
		if missingPath(e) {
			if e = dst.Remove(name); e != nil && !missingPath(e) {
				return e
			}
			continue
		}
		if e != nil {
			return e
		}
		if info.IsDir() {
			if old, err := dst.Lstat(name); err == nil && !old.IsDir() {
				if err = dst.Remove(name); err != nil {
					return err
				}
			}
			continue
		}
		if e = dst.MkdirAll(filepath.Dir(name), 0755); e != nil {
			return e
		}
		if e = dst.RemoveAll(name); e != nil && !missingPath(e) {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, e := src.Readlink(name)
			if e != nil {
				return e
			}
			if e = dst.Symlink(link, name); e != nil {
				return e
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("cannot snapshot %s (%s)", name, info.Mode())
		}
		if e = copyRegular(src, dst, name, info.Mode().Perm()); e != nil {
			return e
		}
	}
	return nil
}
func copyRegular(src, dst *os.Root, name string, mode os.FileMode) error {
	in, e := src.Open(name)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if e != nil {
		return e
	}
	_, e = io.Copy(out, in)
	closeErr := out.Close()
	return errors.Join(e, closeErr)
}

func (x *execution) reviewInput(ctx context.Context) error {
	if name := x.cp.ReviewInput; name != "" {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || !strings.HasPrefix(name, "input-") {
			return errors.New("invalid saved review workspace")
		}
		x.work = filepath.Join(x.path, name)
		x.run.Base = x.cp.InputRevision
		_, err := revision(ctx, x.work)
		return err
	}
	head, err := revision(ctx, x.work)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(x.plan.Checks) > 0 {
			return fmt.Errorf("explicit checks need an isolated Git candidate: %w", err)
		}
		// Without a revision nothing proves the input is what the saved
		// sessions read, so they run again.
		if len(x.cp.Sessions) > 0 && x.opts.Log != nil {
			fmt.Fprintf(x.opts.Log, "%s is not a git repository, so ax cannot tell whether its files changed: the %d saved session(s) run again\n", x.work, len(x.cp.Sessions))
		}
		clear(x.cp.Sessions)
		clear(x.cp.Files)
		return nil
	}
	dir, err := os.MkdirTemp(x.path, "input-*")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	base, err := captureReview(ctx, x.work, dir, head, "", false, x.privateState)
	if err != nil {
		return err
	}
	tree, err := git(ctx, dir, nil, "write-tree")
	if err != nil {
		return err
	}
	oldTree, err := git(ctx, dir, nil, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return err
	}
	x.cp.InputRevision = head
	if string(oldTree) != string(tree) {
		if _, err = git(ctx, dir, nil, "commit", "--quiet", "-m", "ax captured review input"); err != nil {
			return err
		}
		x.cp.InputRevision = head + ":" + strings.TrimSpace(string(tree))
	}
	clear(x.cp.Sessions)
	clear(x.cp.Files)
	x.work, x.cp.ReviewInput, x.run.Base, x.cp.Base = dir, filepath.Base(dir), x.cp.InputRevision, base
	keep = true
	return nil
}

func privateStatePath(ctx context.Context, dir, store string) (string, error) {
	root, gitErr := repositoryRoot(ctx, dir)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if gitErr != nil {
		root = dir
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	state, err := filepath.EvalSymlinks(store)
	if err != nil {
		return "", err
	}
	state, err = filepath.Abs(state)
	if err != nil {
		return "", err
	}
	if configured := os.Getenv(dirs.StateVariable); configured != "" {
		if outer, err := filepath.EvalSymlinks(configured); err == nil {
			if outer, err = filepath.Abs(outer); err == nil {
				if rel, err := filepath.Rel(outer, state); err == nil && filepath.IsLocal(rel) {
					if fromProject, err := filepath.Rel(root, outer); err == nil && filepath.IsLocal(fromProject) && fromProject != "." {
						state = outer
					}
				}
			}
		}
	}
	path, err := filepath.Rel(root, state)
	if err != nil || !filepath.IsLocal(path) {
		return "", nil
	}
	if path == "." || gitErr != nil {
		return "", errors.New("isolating private ax state requires a separate state directory or a Git project")
	}
	path = filepath.ToSlash(path)
	for _, args := range [][]string{
		{"--literal-pathspecs", "ls-files", "-z", "--", path},
		{"--literal-pathspecs", "log", "--all", "HEAD", "-1", "--format=%H", "--", path},
	} {
		data, err := git(ctx, root, nil, args...)
		if err != nil {
			return "", err
		}
		if len(data) != 0 {
			return "", errors.New("private ax state is tracked by Git; move it outside the project history before running agents")
		}
	}
	return path, nil
}

// addPresent stages the changed files that still exist in dir; deleted ones
// are picked up by the later add -A.
func addPresent(ctx context.Context, dir string, changed []byte) error {
	var present bytes.Buffer
	for raw := range bytes.SplitSeq(changed, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		st, err := os.Lstat(filepath.Join(dir, string(raw)))
		if err == nil && !st.IsDir() {
			present.Write(raw)
			present.WriteByte(0)
		}
	}
	if present.Len() == 0 {
		return nil
	}
	_, err := git(ctx, dir, present.Bytes(), "--literal-pathspecs", "add", "-f", "--pathspec-from-file=-", "--pathspec-file-nul")
	return err
}

// gitlinkUpdates builds the index-info lines that give the candidate the
// source's submodule commits.
func gitlinkUpdates(links, candidateLinks map[string]string, head string) []byte {
	var updates bytes.Buffer
	for _, name := range sortedLinkNames(links, candidateLinks) {
		link, before := links[name], candidateLinks[name]
		if link == before {
			continue
		}
		if link == "" {
			fmt.Fprintf(&updates, "0 %s\t%s%c", strings.Repeat("0", len(head)), name, 0)
			continue
		}
		fmt.Fprintf(&updates, "160000 %s\t%s%c", link, name, 0)
	}
	return updates.Bytes()
}

// previousIfUnchanged is the review base when the caller gave none: HEAD, or
// its parent when the working tree has no changes so the review has something to show.
func previousIfUnchanged(ctx context.Context, source, head string, unchanged bool) string {
	if unchanged {
		if previous, err := git(ctx, source, nil, "rev-parse", "HEAD^"); err == nil {
			return strings.TrimSpace(string(previous))
		}
	}
	return head
}

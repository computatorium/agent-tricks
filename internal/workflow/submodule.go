package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func checkoutSubmodules(ctx context.Context, source, destination, private string) error {
	links, err := stagedGitlinks(ctx, destination)
	if err != nil || len(links) == 0 {
		return err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	destination, err = filepath.EvalSymlinks(destination)
	if err != nil {
		return err
	}
	dst, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer dst.Close()
	for _, name := range sortedLinkNames(links, nil) {
		if private != "" && (private == name || strings.HasPrefix(private, name+"/")) {
			return fmt.Errorf("move private ax state outside Git submodule %q before creating an isolated checkout", name)
		}
		rel := filepath.FromSlash(name)
		srcPath := filepath.Join(source, rel)
		info, err := os.Lstat(filepath.Join(srcPath, ".git"))
		if missingPath(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("cannot isolate submodule %q with an unsupported .git entry", name)
		}
		resolved, err := filepath.EvalSymlinks(srcPath)
		if err != nil || resolved != srcPath {
			return fmt.Errorf("cannot isolate submodule %q through a symbolic link", name)
		}
		if err := dst.MkdirAll(rel, 0755); err != nil {
			return err
		}
		dstPath := filepath.Join(destination, rel)
		resolved, err = filepath.EvalSymlinks(dstPath)
		if err != nil || resolved != dstPath {
			return fmt.Errorf("cannot create isolated submodule %q through a symbolic link", name)
		}
		if err := checkoutSubmodule(ctx, srcPath, dstPath, links[name]); err != nil {
			return fmt.Errorf("isolating submodule %q at %s: %w", name, links[name], err)
		}
	}
	return nil
}

func checkoutSubmodule(ctx context.Context, source, destination, pin string) error {
	top, err := repositoryRoot(ctx, source)
	if err != nil {
		return err
	}
	top, err = filepath.EvalSymlinks(top)
	if err != nil {
		return err
	}
	if top != source {
		return errors.New("submodule working tree does not own its Git directory")
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("submodule destination is not empty")
	}
	format := "sha1"
	if len(pin) == 64 {
		format = "sha256"
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--template=", "--object-format=" + format},
		{"fetch", "--quiet", "--no-tags", "--recurse-submodules=no", "--", source, pin},
		{"checkout", "--quiet", "--detach", "--no-recurse-submodules", pin},
	} {
		cmd := gitCommand(ctx, destination, args...)
		cmd.Env = append(cmd.Environ(), "GIT_ALLOW_PROTOCOL=file", "GIT_NO_LAZY_FETCH=1",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if _, err := gitOutput(ctx, cmd, nil, args[0]); err != nil {
			return err
		}
	}
	return checkoutSubmodules(ctx, source, destination, "")
}

var errSubmoduleEdits = errors.New("worker changed submodule contents")

func checkSubmoduleEdits(ctx context.Context, dir string) error {
	status, err := git(ctx, dir, nil, "status", "--porcelain=v2", "-z", "--ignore-submodules=none", "--untracked-files=normal")
	if err != nil {
		return err
	}
	for row := range strings.SplitSeq(string(status), "\x00") {
		fields := strings.SplitN(row, " ", 4)
		if len(fields) < 4 || fields[0] != "1" && fields[0] != "2" {
			continue
		}
		sub := fields[2]
		if len(sub) == 4 && sub[0] == 'S' && sub[2:] != ".." {
			return fmt.Errorf("%w; recover the edits from the retained checkout at %s before retrying", errSubmoduleEdits, dir)
		}
	}
	return nil
}

// The patch carries only the gitlink, never the submodule's objects. A commit
// created in the worker must survive until the user can recover its contents.
func checkSubmodulePins(ctx context.Context, destination, worker string) error {
	base, err := stagedGitlinks(ctx, destination)
	if err != nil {
		return err
	}
	links, err := stagedGitlinks(ctx, worker)
	if err != nil {
		return err
	}
	for path, pin := range links {
		if pin == base[path] {
			continue
		}
		module := filepath.Join(destination, filepath.FromSlash(path))
		if _, err := os.Stat(filepath.Join(module, ".git")); err == nil {
			if _, err := git(ctx, module, nil, "cat-file", "-e", pin+"^{commit}"); err == nil {
				continue
			}
		}
		return fmt.Errorf("%w; recover submodule %s at %s from the retained checkout at %s", errSubmoduleEdits, path, pin, worker)
	}
	return nil
}

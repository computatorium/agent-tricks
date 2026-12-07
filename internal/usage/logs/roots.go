package logs

import (
	"path/filepath"
	"strings"
	"time"
)

// Options configure a Store.
type Options struct {
	Home      string                       // home directory; tests pass t.TempDir()
	Env       func(string) string          // os.Getenv in production
	LookPath  func(string) (string, error) // exec.LookPath in production
	GOOS      string                       // runtime.GOOS in production; lets one machine test every platform's paths
	CacheDir  string                       // usage.CacheDir() in production
	UseCache  bool
	LiveScan  bool // dashboard scans revisit active files between complete checks
	Now       func() time.Time
	Harnesses []string            // IDs to read; empty means all
	ExtraDirs map[string][]string // harness ID to extra data directories, each read as another account
}

// expand replaces a leading ~ with the home directory.
func expand(home, path string) string {
	switch {
	case path == "~":
		return home
	case strings.HasPrefix(path, "~/"), strings.HasPrefix(path, `~\`):
		return filepath.Join(home, filepath.FromSlash(path[2:]))
	}
	return filepath.FromSlash(path)
}

// dataDirs lists the data directories of an adapter: its defaults for the
// operating system, the first replaced by the environment override, then the
// extra directories of other accounts. Duplicates are dropped.
func (o Options) dataDirs(a Adapter) []string {
	defaults := a.Dirs.For(o.GOOS)
	var dirs []string
	for i, dir := range defaults {
		if i == 0 && a.Env != "" && o.Env != nil && o.Env(a.Env) != "" {
			dir = o.Env(a.Env)
		}
		dirs = append(dirs, filepath.Clean(expand(o.Home, dir)))
	}
	for _, extra := range o.ExtraDirs[a.ID] {
		dirs = append(dirs, filepath.Clean(expand(o.Home, extra)))
	}
	if len(dirs) < 2 {
		return dirs
	}
	seen := map[string]bool{}
	unique := dirs[:0]
	for _, dir := range dirs {
		if real := resolved(dir); !seen[real] {
			seen[real] = true
			unique = append(unique, dir)
		}
	}
	return unique
}

// resolved is path with its links followed, or path itself when they cannot
// be. Two names for one directory must not be read twice.
func resolved(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return path
}

// searched lists the directories shown to the user, with ~ for the home
// directory.
func (o Options) searched(a Adapter) []string {
	var roots []string
	for _, dir := range a.Dirs.For(o.GOOS) {
		for _, sub := range a.Subdirs {
			if sub == "." {
				roots = append(roots, dir)
			} else {
				roots = append(roots, dir+"/"+sub)
			}
		}
	}
	return roots
}

package reset

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// targets resolves one glob match to the paths a row clears. Children rows
// clear the contents of a directory; Except drops named matches.
func targets(match string, e Entry) ([]string, error) {
	if slices.Contains(e.Except, filepath.Base(match)) {
		return nil, nil
	}
	if !e.Children {
		return []string{match}, nil
	}
	// A symlinked directory is cleared as a link: reading it would list, and
	// reset would then empty, a directory that may lie outside the harness's.
	info, err := os.Lstat(match)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return []string{match}, nil
	}
	entries, err := os.ReadDir(match)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, nil
		}
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if !axOwned(entry.Name()) && !slices.Contains(e.Except, entry.Name()) {
			paths = append(paths, filepath.Join(match, entry.Name()))
		}
	}
	return paths, nil
}

// axOwned reports names ax's own install uses (the ax skill, ax-reviewer
// agents, ax.ts extensions); reset leaves them so uninstall stays accurate.
func axOwned(name string) bool {
	return name == "ax" || strings.HasPrefix(name, "ax-") || strings.HasPrefix(name, "ax.") || strings.HasPrefix(name, ".ax")
}

// measure sums regular file sizes under path without following symlinks.
func measure(path string) (size int64, files int) {
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries only make the preview's size an undercount
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
			files++
		}
		return nil
	})
	return size, files
}

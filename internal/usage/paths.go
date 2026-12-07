package usage

import (
	"agenttricks/internal/dirs"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Cache file names under CacheDir. Every file ax usage may create is listed
// here so that clean and uninstall remove exactly these.
const (
	EventsCacheName = "events.bin"  // parsed harness logs, a binary file: counts, models, timestamps, IDs, paths; no prompts
	LimitsCacheName = "limits.json" // limit percentages and reset times seen for accounts whose harness keeps only the latest
	SeenCacheName   = "alerts.json" // which budget thresholds have already raised a notification
)

// legacyEventsCacheName is what the events cache was called while it was
// misnamed as JSON; Clean still removes it.
const legacyEventsCacheName = "events.json"

// CacheDir is where ax usage keeps its cache: AX_CACHE_DIR/usage, else the
// platform's user cache directory under ax/usage.
func CacheDir() (string, error) { return dirs.CacheOf(dirs.Usage) }

// CachePaths lists usage cache paths, files first and the
// directory last, so uninstall can remove them (CLAUDE.md R2).
func CachePaths() ([]string, error) {
	dir, err := CacheDir()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, name := range []string{EventsCacheName, legacyEventsCacheName, LimitsCacheName, SeenCacheName} {
		paths = append(paths, filepath.Join(dir, name), filepath.Join(dir, name+".lock"))
	}
	return append(paths, dir), nil
}

// Clean deletes the cache files, their leftover temporary files, and the
// directory if that leaves it empty. It returns the files it removed.
func Clean() (removed []string, err error) {
	paths, err := CachePaths()
	if err != nil {
		return nil, err
	}
	dir := paths[len(paths)-1]
	for _, path := range paths[:len(paths)-1] {
		leftovers, globErr := filepath.Glob(path + ".*.tmp")
		if globErr != nil {
			return removed, fmt.Errorf("list temporary files of %s: %w", path, globErr)
		}
		for _, file := range append([]string{path}, leftovers...) {
			switch err := os.Remove(file); {
			case err == nil:
				removed = append(removed, file)
			case !errors.Is(err, fs.ErrNotExist):
				return removed, fmt.Errorf("remove %s: %w", file, err)
			}
		}
	}
	// The directory stays when it holds files that are not ours.
	if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		if entries, readErr := os.ReadDir(dir); readErr != nil || len(entries) == 0 {
			return removed, fmt.Errorf("remove %s: %w", dir, err)
		}
	}
	return removed, nil
}

// WriteCache replaces a cache file atomically: a temporary file named
// NAME.*.tmp beside it, then a rename.
func WriteCache(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		// Best effort: the temporary file is ours and Clean also removes leftovers.
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name()) // as above
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

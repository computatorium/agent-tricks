package logs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"agenttricks/internal/filelock"
	"agenttricks/internal/usage"
)

// cacheVersion changes whenever the cached shape or what the parsers extract
// changes; a cache with another version is ignored and rebuilt.
const cacheVersion = 5

// load reads the cache. Anything unusable is ignored: the next Scan rebuilds it.
func (s *Store) load() {
	data, err := os.ReadFile(s.cache)
	if err != nil {
		return
	}
	files, err := decodeFiles(data)
	if err != nil {
		return
	}
	for path, rec := range files {
		if !s.validRec(rec) {
			delete(files, path) // an unusable record only costs a re-read of its file
		}
	}
	s.files = files
}

// validRec checks that a cached record has the shape this package writes.
func (s *Store) validRec(rec *fileRec) bool {
	if rec == nil || rec.Size < 0 || rec.Offset < 0 || rec.Offset > rec.Size {
		return false
	}
	if _, known := s.adapter(rec.Harness); !known {
		return false
	}
	for _, r := range rec.Records {
		if r.Time <= 0 || r.Model == "" {
			return false
		}
	}
	return true
}

// Save writes the usage cache if anything changed since it was loaded or last
// saved. Without UseCache it does nothing.
func (s *Store) Save() error {
	if s.cache == "" {
		return nil
	}
	s.scanning.Lock()
	defer s.scanning.Unlock()
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	records := make(map[string]*fileRec, len(s.files))
	for path, rec := range s.files {
		records[path] = rec
	}
	s.dirty = false
	s.mu.Unlock()

	data, err := encodeFiles(records)
	if err != nil {
		return fmt.Errorf("encode %s: %w", s.cache, err)
	}
	if err := writeLocked(s.cache, data); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

// lockWait is how long a save waits for another ax process that holds the lock.
const lockWait = 2 * time.Second

// writeLocked replaces the cache under the cache lock, so two ax processes
// do not interleave. Where locking is unsupported the atomic rename still
// keeps the file whole.
func writeLocked(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	lock, err := filelock.AcquireContext(ctx, path+".lock")
	switch {
	case err == nil:
		defer lock.Close()
	case !errors.Is(err, errors.ErrUnsupported):
		return fmt.Errorf("lock %s: %w", path, err)
	}
	return usage.WriteCache(path, data)
}

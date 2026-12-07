package logs

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"maps"

	"os"
	"path/filepath"
	"slices"
	"strings"
)

// found is a log file seen during a scan.
type found struct {
	adapter *Adapter
	root    string
	path    string
	size    int64
	mtime   int64
}

// isPiSubagentRun reports whether a Pi log is the session of a subagent run,
// which Pi keeps in a run-N folder inside its parent session's folder.
func isPiSubagentRun(path string) bool {
	return filepath.Base(path) == "session.jsonl" && strings.HasPrefix(filepath.Base(filepath.Dir(path)), "run-")
}

func (a Adapter) accepts(name, dir string) bool {
	if !strings.HasSuffix(name, a.ext) || !strings.HasPrefix(name, a.prefix) {
		return false
	}
	return len(a.parents) == 0 || slices.Contains(a.parents, filepath.Base(dir))
}

// discover lists the readable files of every enabled adapter and counts the
// files of opaque ones.
func (s *Store) discover() (files []found, counts map[string]int, present map[string]bool) {
	counts, present = map[string]int{}, map[string]bool{}
	files = s.discovered[:0]
	now := s.opts.Now()
	if s.opts.LiveScan && (s.nextColdScan.IsZero() || !now.Before(s.nextColdScan)) {
		s.directories = make(map[directoryKey]*directoryListing)
		s.nextColdScan = now.Add(coldScanInterval)
	}
	for i := range s.adapters {
		a := &s.adapters[i]
		names := map[string]bool{}
		read := map[string]bool{} // directories already walked, by where they really are
		roots := s.opts.dataDirs(*a)
		for _, root := range roots {
			if info, err := os.Stat(root); err == nil && info.IsDir() {
				present[a.ID] = true
			} else {
				continue
			}
			for _, sub := range a.Subdirs {
				// An account may link a shared log folder to another account's.
				dir := filepath.Join(root, filepath.FromSlash(sub))
				if len(roots) > 1 || len(a.Subdirs) > 1 {
					real := resolved(dir)
					if read[real] {
						continue
					}
					read[real] = true
				}
				s.walk(*a, dir, 0, now, func(path string, size, mtime int64) {
					if a.oncePerName {
						key := root + "\x00" + filepath.Base(path)
						if names[key] {
							return
						}
						names[key] = true
					}
					counts[a.ID]++
					if !a.Opaque {
						files = append(files, found{a, root, path, size, mtime})
					}
				})
			}
		}
	}
	if len(files) < len(s.discovered) {
		clear(s.discovered[len(files):])
	}
	s.discovered = files
	return files, counts, present
}

// Scan reads new and changed files and forgets deleted ones. progress, if not
// nil, receives the fraction of pending bytes read so far.
func (s *Store) Scan(ctx context.Context, progress func(fraction float64)) (bool, error) {
	s.scanning.Lock()
	defer s.scanning.Unlock()
	files, counts, present := s.discover()

	// Scan and Save own scanning. All other users of the index only read it.
	old := s.files

	membershipChanged := len(files) != len(old)
	var pending []found
	var total int64
	for _, f := range files {
		if old[f.path] == nil {
			membershipChanged = true
		}
		if rec := old[f.path]; rec == nil || rec.Size != f.size || rec.MTime != f.mtime || rec.Root != f.root {
			pending = append(pending, f)
			total += f.size
		}
	}
	updated := map[string]*fileRec{}
	var done int64
	for _, f := range pending {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("scan usage logs: %w", err)
		}
		if rec := s.read(f, old[f.path]); rec != nil {
			updated[f.path] = rec
		}
		done += f.size
		if progress != nil {
			progress(float64(done) / float64(max(total, 1)))
		}
	}
	var seen map[string]bool
	if membershipChanged {
		seen = make(map[string]bool, len(files))
		for _, f := range files {
			seen[f.path] = true
		}
	}
	return s.apply(old, seen, updated, counts, present), nil
}

// apply publishes a scan's results and reports whether events or limit
// records changed.
func (s *Store) apply(old map[string]*fileRec, seen map[string]bool, updated map[string]*fileRec, counts map[string]int, present map[string]bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := !maps.Equal(s.counts, counts) || !maps.Equal(s.present, present)
	s.counts, s.present = counts, present
	s.dirty = s.dirty || len(updated) > 0
	if seen != nil {
		for path := range old {
			if !seen[path] {
				delete(s.files, path)
				changed, s.dirty = true, true
			}
		}
	}
	for path, rec := range updated {
		before := old[path]
		s.files[path] = rec
		changed = changed || differs(before, rec)
	}
	if changed {
		s.generation++
		s.current = nil
	}
	return changed
}

// differs reports whether a re-read file changed what it contributes.
func differs(before, after *fileRec) bool {
	if before == nil {
		return len(after.Records) > 0 || len(after.State.Windows) > 0 || len(after.State.Hits) > 0
	}
	return after.fresh || len(after.Records) != len(before.Records) ||
		len(after.State.Windows) != len(before.State.Windows) || len(after.State.Hits) != len(before.State.Hits) ||
		after.Subagent != before.Subagent || after.Root != before.Root
}

const (
	maxLine      = 16 << 20 // a longer line is skipped, never held
	maxWhole     = 64 << 20 // a longer whole-file log is not read
	headBytes    = 256      // how much of a file's start identifies it between scans
	readBufBytes = 1 << 16
)

// headSum fingerprints the first n bytes of the file.
func headSum(file *os.File, n int) (uint32, bool) {
	buf := make([]byte, n)
	if _, err := file.ReadAt(buf, 0); err != nil {
		return 0, false
	}
	sum := fnv.New32a()
	sum.Write(buf)
	return sum.Sum32(), true
}

// readLine returns the next line of the reader and the bytes it used. complete
// is false for a last line still being written. A line over maxLine comes back
// nil, so a hostile file cannot make ax hold it.
func readLine(r *bufio.Reader) (line []byte, size int, complete bool) {
	var buf []byte
	over := false
	for first := true; ; first = false {
		chunk, err := r.ReadSlice('\n')
		size += len(chunk)
		switch {
		case over || len(buf)+len(chunk) > maxLine:
			over, buf = true, nil
		case first && err == nil:
			return chunk, size, true
		default:
			buf = append(buf, chunk...)
		}
		if err != bufio.ErrBufferFull {
			return buf, size, err == nil
		}
	}
}

// read parses what is new in one file. It returns nil when the file cannot be
// read, which leaves the old record in place until the next scan. A file whose
// start no longer matches what was read before was replaced, not appended to,
// and is read from the start.
func (s *Store) read(f found, old *fileRec) *fileRec {
	file, err := s.open(f.path)
	if err != nil {
		return nil
	}
	defer file.Close()
	restart := old == nil || f.size < old.Offset || (f.size == old.Size && f.mtime != old.MTime) || f.adapter.whole != nil || old.Root != f.root
	if !restart && old.State.HeadLen > 0 {
		sum, ok := headSum(file, old.State.HeadLen)
		restart = !ok || sum != old.State.Head
	}
	rec := &fileRec{fresh: old != nil && restart, Harness: f.adapter.ID, Root: f.root, Subagent: f.adapter.subagent != nil && f.adapter.subagent(f.path)}
	if !restart {
		rec.Offset, rec.State = old.Offset, old.State.clone()
		rec.Records = old.Records[:len(old.Records):len(old.Records)]
	}
	if f.adapter.whole != nil {
		if f.size > maxWhole {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(file, maxWhole))
		if err != nil {
			return nil
		}
		f.adapter.whole(data, &rec.State, &rec.Records)
		rec.Offset += int64(len(data))
	} else {
		if _, err := file.Seek(rec.Offset, io.SeekStart); err != nil {
			return nil
		}
		reader := bufio.NewReaderSize(file, readBufBytes)
		for {
			line, size, complete := readLine(reader)
			if !complete { // a half-written last line waits for the next read
				break
			}
			rec.Offset += int64(size)
			if line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'}); len(line) > 0 {
				f.adapter.line(line, &rec.State, &rec.Records)
			}
		}
		if rec.State.HeadLen == 0 && rec.Offset > 0 {
			n := int(min(rec.Offset, headBytes))
			if sum, ok := headSum(file, n); ok {
				rec.State.Head, rec.State.HeadLen = sum, n
			}
		}
	}
	// A file that grew between the stat and the read is longer than f.size; the
	// stale size and time make the next scan read the rest.
	rec.Size, rec.MTime = max(f.size, rec.Offset), f.mtime
	return rec
}

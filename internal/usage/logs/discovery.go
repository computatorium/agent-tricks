package logs

import (
	"os"
	"path/filepath"
	"time"
)

const (
	coldScanInterval         = 15 * time.Second
	activeLogAge             = 30 * time.Minute
	directoryStampResolution = 2 * time.Second
)

type directoryKey struct{ adapter, path string }
type logEntry struct {
	path        string
	size, mtime int64
}

type directoryListing struct {
	info     os.FileInfo
	children []string
	logs     []logEntry
}

// A directory timestamp tracks membership, while an active file's own timestamp
// tracks appends. Rechecking the entire tree periodically also covers resumed
// old sessions and filesystems that coarsen directory timestamps.
func (s *Store) walk(a Adapter, dir string, level int, now time.Time, visit func(string, int64, int64)) {
	key := directoryKey{a.ID, dir}
	var listing *directoryListing
	var info os.FileInfo
	if s.opts.LiveScan {
		var err error
		if level == 0 {
			// The log root may deliberately link to a shared account folder.
			info, err = os.Stat(dir)
		} else {
			info, err = os.Lstat(dir)
		}
		if err != nil || !info.IsDir() {
			delete(s.directories, key)
			return
		}
		// Some filesystems reuse a directory mtime for changes in one clock
		// tick. Recheck very recent listings until that ambiguity has passed.
		canReuse := now.Sub(info.ModTime()) > directoryStampResolution
		if cached := s.directories[key]; canReuse && cached != nil && cached.info.ModTime().Equal(info.ModTime()) && os.SameFile(cached.info, info) {
			listing = cached
		}
	}
	reused := listing != nil
	if !reused {
		listing = readDirectory(a, dir, level, info)
		if listing == nil {
			return
		}
		if s.opts.LiveScan {
			s.directories[key] = listing
		}
	}
	hotSince := now.Add(-activeLogAge).UnixNano()
	for i := range listing.logs {
		log := &listing.logs[i]
		if !reused || log.mtime >= hotSince || log.size < 0 {
			// Windows directory entries can lag behind active appends. Lstat also
			// prevents a regular log replaced by a symlink from being followed.
			stat, err := os.Lstat(log.path)
			if err != nil || !stat.Mode().IsRegular() {
				log.size = -1
				continue
			}
			log.size, log.mtime = stat.Size(), stat.ModTime().UnixNano()
		}
		visit(log.path, log.size, log.mtime)
	}
	for _, child := range listing.children {
		s.walk(a, child, level+1, now, visit)
	}
}

func readDirectory(a Adapter, dir string, level int, info os.FileInfo) *directoryListing {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	listing := &directoryListing{info: info}
	for _, entry := range entries {
		if entry.IsDir() {
			if !a.shallow && (a.maxDepth == 0 || level < a.maxDepth) {
				listing.children = append(listing.children, filepath.Join(dir, entry.Name()))
			}
		} else if entry.Type()&os.ModeSymlink == 0 && a.accepts(entry.Name(), dir) {
			listing.logs = append(listing.logs, logEntry{path: filepath.Join(dir, entry.Name())})
		}
	}
	return listing
}

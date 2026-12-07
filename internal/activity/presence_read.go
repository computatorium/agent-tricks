package activity

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"agenttricks/internal/awake"
	"agenttricks/internal/dirs"
)

type cachedPresence struct {
	info os.FileInfo
	live Presence
	ok   bool
}

func (s *readerState) hookDir() (string, error) {
	if s.options.HookDir != "" {
		return s.options.HookDir, nil
	}
	dir, err := dirs.StateOf(dirs.Hook)
	if err != nil {
		return "", fmt.Errorf("find the hook directory: %w", err)
	}
	return dir, nil
}

func (s *readerState) readPresence(now time.Time, o *Overview) error {
	dir, err := s.hookDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("list %s: %w", dir, err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !isPresenceName(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		p, ok, info := s.session(path)
		if info == nil {
			continue
		}
		if expired(p, ok, info, now) {
			s.expire(path, info)
			continue
		}
		seen[path] = true
		if ok {
			o.Live = append(o.Live, liveOf(p))
		}
	}
	for path := range s.presence {
		if !seen[path] {
			delete(s.presence, path)
		}
	}
	sortLive(o.Live)
	return nil
}

// session reads one presence file, again only when it changed; info is nil
// when the file is gone.
func (s *readerState) session(path string) (Presence, bool, os.FileInfo) {
	info, err := os.Stat(path)
	if err != nil {
		return Presence{}, false, nil
	}
	if c, ok := s.presence[path]; ok && unchanged(c.info, info) {
		return c.live, c.ok, info
	}
	p, ok := Load(path)
	ok = ok && p.Session != "" // a legacy file holds only a prompt time
	s.presence[path] = cachedPresence{info: info, live: p, ok: ok}
	return p, ok, info
}

// expired reports whether a presence file outlived its session: it was last
// seen, or for a legacy or broken file last written, longer ago than a
// session lives.
func expired(p Presence, ok bool, info os.FileInfo, now time.Time) bool {
	last := info.ModTime()
	if ok {
		last = p.Seen
	}
	return now.Sub(last) > awake.SessionTTL
}

// expire removes a presence file that outlived its session, so it is not
// stat'ed on every read for ever. A hook that just replaced the file wrote a
// new one, which is kept.
func (s *readerState) expire(path string, read os.FileInfo) {
	delete(s.presence, path)
	if now, err := os.Stat(path); err != nil || !os.SameFile(read, now) {
		return
	}
	_ = os.Remove(path) // ax's own state; a file another reader removed first is gone either way
}

func liveOf(p Presence) Live {
	state := p.State
	if _, err := ParseLiveState(string(state)); err != nil {
		state = LiveIdle
	}
	return Live{Harness: p.Host, Session: p.Session, Project: p.Dir, Model: p.Model, State: state, Since: p.Since, Seen: p.Seen, Subagents: p.Subagents}
}

func sortLive(list []Live) {
	// Waiting needs the user most, then working, then idle.
	order := []LiveState{LiveWaiting, LiveWorking, LiveIdle}
	slices.SortStableFunc(list, func(a, b Live) int {
		if d := slices.Index(order, a.State) - slices.Index(order, b.State); d != 0 {
			return d
		}
		if d := b.Seen.Compare(a.Seen); d != 0 {
			return d
		}
		return compareText(a.Session, b.Session)
	})
}

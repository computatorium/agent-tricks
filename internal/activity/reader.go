package activity

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"agenttricks/internal/awake"
	"agenttricks/internal/dirs"
)

const (
	defaultSince = 7 * 24 * time.Hour
	awakeEvery   = 5 * time.Second
)

type readerState struct {
	options  Options
	here     string                  // the name of the current project's state directory; "" when none
	projects map[string]*projectRuns // by state.json path
	presence map[string]cachedPresence
	receipts map[string]cachedReceipt
	awake    awake.State
	awakeAt  time.Time
	awakeErr error
	decodes  int // how many state files were decoded; tests watch it
}

// unchanged reports whether a file is the one a cache entry was made from: the
// same file, not a replacement at the same path, with the same size and time.
func unchanged(cached, now os.FileInfo) bool {
	return cached != nil && os.SameFile(cached, now) && cached.Size() == now.Size() && cached.ModTime().Equal(now.ModTime())
}

func newReaderState(o Options) *readerState {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Awake == nil {
		o.Awake = awake.Status
	}
	if o.Since == 0 {
		o.Since = defaultSince
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	o.Current = resolved(o.Current)
	s := &readerState{options: o, projects: map[string]*projectRuns{}, presence: map[string]cachedPresence{}, receipts: map[string]cachedReceipt{}}
	if o.Current != "" {
		// Without a state directory nothing is ax's current project, and every
		// Next command names its project.
		if dir, err := dirs.Project(o.Current); err == nil {
			s.here = filepath.Base(dir)
		}
	}
	return s
}

// resolved is the path as ax stores projects: absolute, links followed.
func resolved(path string) string {
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return path
}

func (s *readerState) read(ctx context.Context) (Overview, error) {
	now := s.options.Now()
	overview := Overview{At: now, Live: []Live{}, Runs: []Run{}, Briefs: []Brief{}}
	if err := s.readRuns(now, &overview); err != nil {
		return overview, err
	}
	if err := s.readPresence(now, &overview); err != nil {
		return overview, err
	}
	if err := s.readHooks(&overview); err != nil {
		return overview, err
	}
	s.readAwake(ctx, now, &overview)
	overview.Loaded = true
	return overview, nil
}

func (s *readerState) stateDir() (string, error) {
	if s.options.StateDir != "" {
		return s.options.StateDir, nil
	}
	return dirs.State()
}

func (s *readerState) readRuns(now time.Time, o *Overview) error {
	root, err := s.stateDir()
	if err != nil {
		return fmt.Errorf("find the state directory: %w", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("list %s: %w", root, err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() || !dirs.IsProjectName(entry.Name()) {
			continue
		}
		folder := filepath.Join(root, entry.Name())
		path := filepath.Join(folder, "state.json")
		seen[path] = true
		project := s.project(path)
		if project == nil {
			continue
		}
		o.Notes = append(o.Notes, project.notes...)
		at := place{here: s.here != "" && entry.Name() == s.here, gone: missing(project.project)}
		for _, run := range project.runs {
			if run, keep := s.placeRun(run, folder, at, now); keep {
				o.Runs = append(o.Runs, run)
			}
		}
		if project.brief != nil {
			o.Briefs = append(o.Briefs, *project.brief)
		}
	}
	for path := range s.projects {
		if !seen[path] {
			delete(s.projects, path)
		}
	}
	sortRuns(o.Runs)
	slices.SortFunc(o.Briefs, func(a, b Brief) int { return compareText(a.Project, b.Project) })
	return nil
}

// placeRun fills in what a run's state file cannot say: whether it is live,
// old, and the command that continues it. keep is false for a completed run
// older than Options.Since.
func (s *readerState) placeRun(run Run, folder string, at place, now time.Time) (Run, bool) {
	old := now.Sub(run.Updated) > s.options.Since
	if run.State == RunCompleted {
		return run, !old
	}
	if run.Project == "" && at.here {
		run.Project = s.options.Current
	}
	run.Old = old
	run.Active = active(run, folder, now)
	run.Next = nextCommand(run, at, s.options.GOOS)
	return run, true
}

// missing reports whether a recorded project directory is gone; an unknown
// project is not missing.
func missing(project string) bool {
	if project == "" {
		return false
	}
	_, err := os.Stat(project)
	return os.IsNotExist(err)
}

// project returns the decoded runs of one state file, decoding again only when
// the file changed. A failed stat skips the file. An open or decode error is
// shown until the file changes, so the dashboard does not retry the same file
// on every read.
func (s *readerState) project(path string) *projectRuns {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if cached := s.projects[path]; cached != nil && unchanged(cached.info, info) {
		return cached
	}
	s.decodes++
	decoded, err := decodeProject(path)
	if err != nil {
		decoded = &projectRuns{notes: []string{err.Error()}}
	}
	decoded.info = info
	s.projects[path] = decoded
	return decoded
}

func sortRuns(runs []Run) {
	slices.SortStableFunc(runs, func(a, b Run) int {
		if unfinished := (a.State != RunCompleted) != (b.State != RunCompleted); unfinished {
			if a.State != RunCompleted {
				return -1
			}
			return 1
		}
		return b.Updated.Compare(a.Updated)
	})
}

func compareText(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// readAwake asks at most every few seconds: the status probe can start
// processes, and a dashboard reads on every tick.
func (s *readerState) readAwake(ctx context.Context, now time.Time, o *Overview) {
	if s.awakeAt.IsZero() || now.Sub(s.awakeAt) >= awakeEvery {
		s.awake, s.awakeErr = s.options.Awake(ctx)
		s.awakeAt = now
	}
	o.Awake = s.awake
	if s.awakeErr != nil {
		o.Notes = append(o.Notes, fmt.Sprintf("keep-awake state is unavailable: %v", s.awakeErr))
	}
}

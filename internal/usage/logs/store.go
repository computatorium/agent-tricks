package logs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"agenttricks/internal/usage"
)

var _ usage.EventSource = (*Store)(nil)

// fileRec is everything kept about one log file. A published record is never
// modified: a read builds a new one.
type fileRec struct {
	Harness  string     `json:"harness"`
	Root     string     `json:"root"`
	Size     int64      `json:"size"`
	MTime    int64      `json:"mtime"`
	Offset   int64      `json:"off"` // bytes parsed; a half-written last line waits beyond it
	Subagent bool       `json:"sub,omitempty"`
	State    parseState `json:"state"`
	Records  []record   `json:"events"`
	fresh    bool       // read again from the start
}

// view is what Events, LimitSamples, LimitHits and Harnesses return, rebuilt
// from the files whenever they change.
type view struct {
	events   []usage.Event
	samples  []usage.LimitSample
	hits     []usage.LimitHit
	requests map[string]int
}

// Store holds the parsed events of every log file, kept current by Scan.
type Store struct {
	opts     Options
	adapters []Adapter // those enabled
	all      []Adapter
	cache    string
	open     func(string) (*os.File, error) // replaced by tests to count reads

	directories  map[directoryKey]*directoryListing // live scan cache, owned by scanning
	nextColdScan time.Time
	discovered   []found    // scratch space for successive scans, owned by scanning
	scanning     sync.Mutex // one Scan or Save at a time

	mu         sync.Mutex // guards the fields below
	files      map[string]*fileRec
	generation uint64
	dirty      bool // files differ from what was last saved
	current    *view
	counts     map[string]int  // files found per harness
	present    map[string]bool // harnesses with a data directory
	installed  map[string]bool
}

// Open prepares a store and loads the cache if it is usable. It reads no logs.
func Open(o Options) (*Store, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Env == nil {
		o.Env = func(string) string { return "" }
	}
	if o.LookPath == nil {
		o.LookPath = func(name string) (string, error) { return "", fmt.Errorf("find %s: %w", name, os.ErrNotExist) }
	}
	if o.Home == "" {
		return nil, fmt.Errorf("open usage logs: no home directory")
	}
	if o.GOOS == "" {
		return nil, fmt.Errorf("open usage logs: no operating system")
	}
	s := &Store{opts: o, all: Adapters(), open: os.Open, files: map[string]*fileRec{},
		counts: map[string]int{}, present: map[string]bool{}}
	for _, a := range s.all {
		if len(o.Harnesses) == 0 || slices.Contains(o.Harnesses, a.ID) {
			s.adapters = append(s.adapters, a)
		}
	}
	if o.UseCache {
		if o.CacheDir == "" {
			return nil, fmt.Errorf("open usage logs: no cache directory")
		}
		s.cache = filepath.Join(o.CacheDir, usage.EventsCacheName)
		s.load()
	}
	return s, nil
}

func (s *Store) adapter(id string) (Adapter, bool) {
	for _, a := range s.all {
		if a.ID == id {
			return a, true
		}
	}
	return Adapter{}, false
}

// Generation increases whenever Scan reports a change.
func (s *Store) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Events returns every event without duplicates, oldest first. The slice is
// replaced, never modified, when Scan changes the events.
func (s *Store) Events() []usage.Event { return s.view().events }

// LimitSamples returns the plan limit windows Codex logged, oldest first.
func (s *Store) LimitSamples() []usage.LimitSample { return s.view().samples }

// LimitHits returns requests that plan limits rejected, oldest first, once per window.
func (s *Store) LimitHits() []usage.LimitHit { return s.view().hits }

func (s *Store) view() *view {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		s.current = s.build()
	}
	return s.current
}

// Harnesses reports what was found for every known harness.
func (s *Store) Harnesses() []usage.HarnessStatus {
	requests := s.view().requests
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.installed == nil {
		s.installed = map[string]bool{}
		for _, a := range s.all {
			_, err := s.opts.LookPath(a.Binary)
			s.installed[a.ID] = a.Binary != "" && err == nil
		}
	}
	statuses := make([]usage.HarnessStatus, 0, len(s.all))
	for _, a := range s.all {
		statuses = append(statuses, usage.HarnessStatus{
			ID: a.ID, Name: a.Name, Binary: a.Binary, Installed: s.installed[a.ID] || s.present[a.ID],
			Login: a.Login, Roots: s.opts.searched(a), Files: s.counts[a.ID], Requests: requests[a.ID],
			Opaque: a.Opaque, Note: a.Note, Sources: a.Sources,
		})
	}
	return statuses
}

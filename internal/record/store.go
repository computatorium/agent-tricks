package record

import (
	"agenttricks/internal/failure"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/dirs"
	"agenttricks/internal/filelock"
	"agenttricks/internal/research"
)

type Binding struct {
	catalog.Selection
	SentModel      string `json:"sent_model,omitempty"`
	ReportedModel  string `json:"reported_model,omitempty"`
	ReportedEffort string `json:"reported_effort,omitempty"`
}

type Run struct {
	Findings                              []string           `json:",omitempty"`
	ModelsUsed                            map[string]Binding `json:",omitempty"`
	RepairSessions                        *int
	ReviewTime                            time.Duration
	ModelCalls, InputTokens, OutputTokens *int
	Checks                                []string

	ID, Host, Role, Model, Status, Task, Base, Patch, Error string
	Roles                                                   map[string][]string
	Started                                                 time.Time
	Duration                                                time.Duration
	Calls                                                   int
	Plan                                                    json.RawMessage
	// Progress is each assignment's state, kept by ax run and by a lead that
	// executes an exported plan, so an interrupted plan continues where it stopped.
	Progress map[string]Step `json:",omitempty"`
}
type Snapshot struct {
	Contexts []Context
	ID       string
	Runs     []Run
}
type State struct {
	// Project is the resolved project path, so a reader of every project's
	// state, which is keyed only by a hash, can say where a run lives.
	Project  string           `json:",omitempty"`
	Research []research.Brief `json:",omitempty"`
	Contexts []Context
	Goal     Goal
	Runs     []Run
	Archives []Snapshot
}

func (st *State) ResearchBrief(id string) (*research.Brief, error) {
	for i, b := range slices.Backward(st.Research) {
		if id == b.ID || id == "latest" {
			return &st.Research[i], nil
		}
	}
	return nil, fmt.Errorf("unknown project research brief %q", id)
}

type Store struct{ Dir, Project string }

func Open(project string) (Store, error) {
	path, err := filepath.Abs(project)
	if err != nil {
		return Store{}, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return Store{}, err
	}
	dir, err := dirs.Project(path)
	if err != nil {
		return Store{}, err
	}
	return Store{Dir: dir, Project: path}, nil
}
func ID() string {
	var id [12]byte
	_, _ = rand.Read(id[:]) // Go documents that rand.Read never returns an error
	return hex.EncodeToString(id[:])
}
func (s Store) Read() (State, error) {
	var st State
	f, err := os.Open(filepath.Join(s.Dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	defer f.Close()
	if err = json.NewDecoder(f).Decode(&st); err != nil {
		return st, fmt.Errorf("read saved state in %s: %w", s.Dir, err)
	}
	return st, nil
}

func (s Store) Update(change func(*State) error) error {
	return s.UpdateContext(context.Background(), change)
}

func (s Store) UpdateContext(ctx context.Context, change func(*State) error) error {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return err
	}
	lock, err := filelock.AcquireContext(ctx, filepath.Join(s.Dir, "write.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	st, err := s.Read()
	if err != nil {
		return err
	}
	if err = change(&st); err != nil {
		return err
	}
	if s.Project != "" {
		st.Project = s.Project
	}
	st.pruneOldPlans()
	file, err := os.CreateTemp(s.Dir, ".write-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }() // renamed away on success; a stale temp file is harmless
	err = json.NewEncoder(file).Encode(st)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), filepath.Join(s.Dir, "state.json"))
}

// fullPlansKept is how many of the newest completed runs keep their whole plan.
// Older completed runs keep only the plan's profile, which is all that reports
// read, so state.json does not grow with every run. A run that is not
// completed always keeps its plan because resuming needs it.
const fullPlansKept = 20

func (st *State) pruneOldPlans() {
	kept := 0
	for i := len(st.Runs) - 1; i >= 0; i-- {
		r := &st.Runs[i]
		if r.Status != "completed" || len(r.Plan) == 0 {
			continue
		}
		if kept++; kept <= fullPlansKept {
			continue
		}
		var p struct {
			Profile string `json:"profile"`
		}
		if json.Unmarshal(r.Plan, &p) != nil || p.Profile == "" {
			r.Plan = nil
			continue
		}
		r.Plan, _ = json.Marshal(p) // a struct of one string cannot fail to encode
	}
}

func (s Store) Save(ctx context.Context, r Run) error {
	return s.UpdateContext(ctx, func(st *State) error {
		for i := range st.Runs {
			if st.Runs[i].ID == r.ID {
				st.Runs[i] = r
				return nil
			}
		}
		st.Runs = append(st.Runs, r)
		return nil
	})
}

type Filter struct {
	Host, Role, Model, ID string
	// Force archives runs still marked running, which a crashed ax leaves
	// behind forever. They are archived as interrupted.
	Force bool
}

func (f Filter) Matches(r Run) bool {
	if f.Host != "" && f.Host != r.Host || f.ID != "" && f.ID != r.ID {
		return false
	}
	if f.Role != "" {
		if ids, ok := r.Roles[f.Role]; ok {
			return f.Model == "" || slices.Contains(ids, f.Model)
		}
		return f.Role == r.Role && (f.Model == "" || f.Model == r.Model)
	}
	if f.Model == "" || f.Model == r.Model {
		return true
	}
	for _, ids := range r.Roles {
		if slices.Contains(ids, f.Model) {
			return true
		}
	}
	return false
}
func (st *State) Archive(f Filter) (string, error) {
	snap := Snapshot{ID: ID()}
	var keep []Run
	for _, r := range st.Runs {
		if f.Matches(r) {
			if r.Status == "running" {
				if !f.Force {
					return "", failure.New("cannot archive the run "+r.ID, "it is still marked as running").WithHint("--force archives it as interrupted, for a run whose ax crashed")
				}
				r.Status = "interrupted"
			}
			snap.Runs = append(snap.Runs, r)
		} else {
			keep = append(keep, r)
		}
	}
	if len(snap.Runs) == 0 {
		return "", errors.New("no matching runs")
	}
	st.Runs = keep
	archived := map[string]bool{}
	for _, r := range snap.Runs {
		archived[r.ID] = true
	}
	var contexts []Context
	for _, c := range st.Contexts {
		if archived[c.Run] {
			snap.Contexts = append(snap.Contexts, c)
		} else {
			contexts = append(contexts, c)
		}
	}
	st.Contexts = contexts
	st.Archives = append(st.Archives, snap)
	return snap.ID, nil
}
func (st *State) Restore(id string) error {
	for i, a := range st.Archives {
		if a.ID == id {
			for _, r := range a.Runs {
				if _, err := st.Find(r.ID); err == nil {
					return fmt.Errorf("run %s already exists", r.ID)
				}
			}
			if err := st.RestoreContexts(a); err != nil {
				return err
			}
			st.Runs = append(st.Runs, a.Runs...)
			st.Archives = slices.Delete(st.Archives, i, i+1)
			slices.SortFunc(st.Runs, func(a, b Run) int { return a.Started.Compare(b.Started) })
			return nil
		}
	}
	return fmt.Errorf("unknown archive %q", id)
}
func (st State) Find(id string) (Run, error) {
	for _, r := range st.Runs {
		if r.ID == id {
			return r, nil
		}
	}
	return Run{}, fmt.Errorf("unknown run %q", id)
}

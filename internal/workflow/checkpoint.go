package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

type session struct {
	ID, Reply, Finding, SentModel string
	Started                       bool   `json:"-"`
	FollowUp, Clarification       string `json:",omitempty"`
	Assignments                   map[string]string
	Patch                         []byte
	Skipped                       bool
	Usage                         host.Usage
	Notes                         []research.Note `json:",omitempty"`
	Elapsed                       time.Duration
}
type checkpoint struct {
	Calls                 int
	Sessions              map[string]session `json:",omitempty"`
	Files                 map[string]string  `json:",omitempty"`
	ReadOnly              bool
	Base                  string
	InputRevision         string          `json:",omitempty"`
	Subdir                string          `json:",omitempty"`
	ReviewInput           string          `json:",omitempty"`
	PrivateState          string          `json:",omitempty"`
	ResearchVersion       int             `json:",omitempty"`
	ResearchTemplate      research.Search `json:",omitempty"`
	SavedResearchHandoff  string          `json:",omitempty"`
	SavedResearchSources  []int           `json:",omitempty"`
	SavedResearchPassages []int           `json:",omitempty"`
	ResearchSeed          string          `json:",omitempty"`
}

func saveCheckpoint(path string, cp checkpoint) error {
	cp.Sessions = nil
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".checkpoint-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // already renamed on success; nothing to report otherwise
	_, err = tmp.Write(b)
	c := tmp.Close()
	if err != nil {
		return err
	}
	if c != nil {
		return c
	}
	return os.Rename(tmp.Name(), path)
}

func (x *execution) loadSessions() error {
	if x.cp.Sessions == nil {
		x.cp.Sessions = make(map[string]session)
	}
	if x.cp.Files == nil {
		x.cp.Files = make(map[string]string)
	}
	dir := filepath.Join(x.path, "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for id, name := range x.cp.Files {
		if !filepath.IsLocal(name) || filepath.Base(name) != name {
			return errors.New("invalid checkpoint session file")
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		var s session
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s.ID != id {
			return fmt.Errorf("checkpoint session %q has ID %q", id, s.ID)
		}
		x.cp.Sessions[id] = s
	}
	for id, s := range x.cp.Sessions {
		if x.cp.Files[id] == "" {
			if err := x.saveSession(s); err != nil {
				return err
			}
		}
	}
	return nil
}

// saveSession writes a session under a name derived from its ID, replacing any
// earlier result for the same session atomically so retries never leave
// orphaned result files behind.
func (x *execution) saveSession(s session) error {
	dir := filepath.Join(x.path, "sessions")
	file, err := os.CreateTemp(dir, ".result-*")
	if err != nil {
		return err
	}
	err = json.NewEncoder(file).Encode(s)
	if err = errors.Join(err, file.Close()); err == nil {
		sum := sha256.Sum256([]byte(s.ID))
		name := "result-" + hex.EncodeToString(sum[:8])
		if err = os.Rename(file.Name(), filepath.Join(dir, name)); err == nil {
			x.cp.Sessions[s.ID] = s
			x.cp.Files[s.ID] = name
			return nil
		}
	}
	return errors.Join(err, os.Remove(file.Name()))
}

func startRun(ctx context.Context, store record.Store, r *record.Run) error {
	return store.UpdateContext(ctx, func(st *record.State) error {
		for i := range st.Runs {
			if st.Runs[i].ID == r.ID {
				if st.Runs[i].Status == "completed" {
					return errors.New("run already completed")
				}
				*r = st.Runs[i]
				r.Status, r.Error = "running", ""
				st.Runs[i] = *r
				return nil
			}
		}
		for _, archive := range st.Archives {
			if slices.ContainsFunc(archive.Runs, func(run record.Run) bool { return run.ID == r.ID }) {
				return errors.New("run has been archived; restore it before resuming")
			}
		}
		r.Status, r.Error = "running", ""
		st.Runs = append(st.Runs, *r)
		return nil
	})
}
func (x *execution) receipts(nodes []core.Assignment, finished bool) []record.Context {
	r := x.run
	r.ModelsUsed = make(map[string]record.Binding)
	r.ReviewTime = 0
	repairs := 0
	var artifacts []record.Context
	for _, a := range nodes {
		s, ok := x.cp.Sessions[a.ID]
		if !ok || s.Skipped {
			continue
		}
		if a.Role == "fixer" {
			repairs++
		}
		if a.Role == "reviewer" {
			r.ReviewTime += s.Elapsed
		}
		b := record.Binding{Selection: a.Model, SentModel: s.SentModel, ReportedModel: s.Usage.ModelID, ReportedEffort: s.Usage.Effort}
		r.ModelsUsed[a.ID] = b
		model := b.ReportedModel
		if model == "" {
			model = b.SentModel
		}
		if model == "" {
			model = a.Model.ID
		}
		if r.Roles == nil {
			r.Roles = make(map[string][]string)
		}
		if !slices.Contains(r.Roles[a.Role], model) {
			r.Roles[a.Role] = append(r.Roles[a.Role], model)
		}
		if finished {
			artifacts = append(artifacts, record.NewContext(*r, a.ID, a.Role, a.Model.Provider, model, s.Reply, b)...)
		}
	}
	r.RepairSessions = &repairs
	r.ModelCalls, r.InputTokens, r.OutputTokens = totals(x.cp.Sessions)
	if len(r.ModelsUsed) != r.Calls {
		r.ModelCalls, r.InputTokens, r.OutputTokens = nil, nil, nil
	}
	return artifacts
}

// invalidate drops the saved sessions of batch, so a resume runs them again
// instead of replaying a result that no longer applies, such as a patch that
// conflicts with the combined change. It returns cause with any save error.
func (x *execution) invalidate(batch []core.Assignment, file string, cause error) error {
	dir := filepath.Join(x.path, "sessions")
	for _, a := range batch {
		delete(x.cp.Sessions, a.ID)
		if name := x.cp.Files[a.ID]; name != "" {
			cause = errors.Join(cause, removeIfPresent(filepath.Join(dir, name)))
			delete(x.cp.Files, a.ID)
		}
	}
	return errors.Join(cause, saveCheckpoint(file, x.cp))
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

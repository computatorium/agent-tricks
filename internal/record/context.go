package record

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type Context struct {
	Run, Session, Host, Provider, Model, Role, Kind, Text, File string
	Selection                                                   string `json:",omitempty"`
}
type ContextFilter struct {
	Run, Session, Host, Provider, Model, Role, Kind string
	NewModels                                       map[string]string
}

func (f ContextFilter) Matches(c Context) bool {
	if f.NewModels != nil {
		next, ok := f.NewModels[c.Role]
		if !ok || next == c.Model || next == c.Selection {
			return false
		}
	}
	return (f.Run == "" || f.Run == c.Run) && (f.Session == "" || f.Session == c.Session) && (f.Host == "" || f.Host == c.Host) && (f.Provider == "" || f.Provider == c.Provider) && (f.Model == "" || f.Model == c.Model) && (f.Role == "" || f.Role == c.Role) && (f.Kind == "" || f.Kind == c.Kind)
}
func (s Store) Finish(ctx context.Context, run Run, contexts []Context) error {
	for i := range contexts {
		c := &contexts[i]
		if len(c.Text) <= 1024 {
			continue
		}
		dir := filepath.Join(s.Dir, "artifacts")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		name := fmt.Sprintf("%x.txt", sha256.Sum256([]byte(c.Text)))
		path := filepath.Join(dir, name)
		tmp, err := os.CreateTemp(dir, ".reply-*")
		if err != nil {
			return err
		}
		_, err = tmp.WriteString(c.Text)
		closeErr := tmp.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(tmp.Name(), path)
		}
		_ = os.Remove(tmp.Name()) // the rename consumed it on success; a leftover temp file is harmless
		if err != nil {
			return err
		}
		cut := 1024
		for !utf8.RuneStart(c.Text[cut]) {
			cut--
		}
		c.Text = c.Text[:cut]
		c.File = filepath.Join("artifacts", name)
	}
	return s.UpdateContext(ctx, func(st *State) error {
		for i := range st.Runs {
			if st.Runs[i].ID == run.ID {
				st.Runs[i] = run
				st.Contexts = slices.DeleteFunc(st.Contexts, func(c Context) bool { return c.Run == run.ID })
				st.Contexts = append(st.Contexts, contexts...)
				return nil
			}
		}
		return fmt.Errorf("run %s disappeared during execution", run.ID)
	})
}

func (st State) contextMatcher(f ContextFilter) func(Context) bool {
	if f.NewModels == nil {
		return f.Matches
	}
	bindings := make(map[string]map[string]Binding, len(st.Runs))
	for _, run := range st.Runs {
		bindings[run.ID] = run.ModelsUsed
	}
	return func(c Context) bool {
		if c.Selection == "" {
			c.Selection = bindings[c.Run][c.Session].ID
		}
		return f.Matches(c)
	}
}

func (st State) MatchingContexts(f ContextFilter) []Context {
	matches := st.contextMatcher(f)
	var result []Context
	for _, c := range st.Contexts {
		if matches(c) {
			result = append(result, c)
		}
	}
	return result
}

var errNoSessionArtifacts = errors.New("no matching session artifacts")

// ArchiveChangedModels is safe to repeat after another run archived the same selection.
func (st *State) ArchiveChangedModels(f ContextFilter) (string, error) {
	id, err := st.ArchiveContexts(f, "archive")
	if errors.Is(err, errNoSessionArtifacts) {
		return "", nil
	}
	return id, err
}

func (st *State) ArchiveContexts(f ContextFilter, action string) (string, error) {
	if action != "archive" && action != "summarize" && action != "reset-to-default" {
		return "", errors.New("use archive, summarize, or reset-to-default")
	}
	matches := st.contextMatcher(f)
	var keep []Context
	snap := Snapshot{ID: ID()}
	for _, c := range st.Contexts {
		if !matches(c) {
			keep = append(keep, c)
			continue
		}
		snap.Contexts = append(snap.Contexts, c)
		if action == "summarize" {
			keep = append(keep, summarized(c))
		}
	}
	if len(snap.Contexts) == 0 {
		return "", errNoSessionArtifacts
	}
	st.Archives = append(st.Archives, snap)
	st.Contexts = keep
	return snap.ID, nil
}
func summarized(c Context) Context {
	words := strings.Fields(c.Text)
	if len(words) > 64 {
		words = append(words[:64], "…")
	}
	c.Text = strings.Join(words, " ")
	c.File = ""
	return c
}

func (st *State) RestoreContexts(s Snapshot) error {
	contexts := slices.Clone(st.Contexts)
	for _, c := range s.Contexts {
		i := slices.IndexFunc(contexts, func(old Context) bool {
			return c.Run == old.Run && c.Session == old.Session && c.Kind == old.Kind
		})
		if i < 0 {
			contexts = append(contexts, c)
			continue
		}
		old := contexts[i]
		if c.Selection == "" {
			c.Selection = old.Selection
		}
		if old.Selection == "" {
			old.Selection = c.Selection
		}
		switch {
		case old == c, summarized(old) == c:
			contexts[i] = old
		case summarized(c) == old:
			contexts[i] = c
		default:
			return fmt.Errorf("conflicting %s for session %s in run %s; archive %s retained", c.Kind, c.Session, c.Run, s.ID)
		}
	}
	st.Contexts = contexts
	return nil
}
func NewContext(run Run, session, role, provider, model, text string, bindings any) []Context {
	item := Context{Run: run.ID, Session: session, Host: run.Host, Role: role, Provider: provider, Model: model, Kind: "transcript", Text: text}
	if binding, ok := bindings.(Binding); ok {
		item.Selection = binding.ID
	}
	result := []Context{item}
	b, e := json.Marshal(bindings)
	if e == nil {
		item.Kind = "binding"
		item.Text = string(b)
		result = append(result, item)
	}
	return result
}

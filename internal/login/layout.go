package login

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/enum"
	"agenttricks/internal/failure"
)

// LinkKind is how a shared part reaches an account directory.
type LinkKind string

const (
	LinkSymlink  LinkKind = "symlink"  // a single-level absolute symbolic link
	LinkJunction LinkKind = "junction" // a Windows directory junction
	LinkCopy     LinkKind = "copy"     // a file copied because Windows made no link; not shared
)

// LinkKinds lists every LinkKind.
func LinkKinds() []LinkKind { return []LinkKind{LinkSymlink, LinkJunction, LinkCopy} }

// ParseLinkKind parses a LinkKind name.
func ParseLinkKind(text string) (LinkKind, error) { return enum.Parse("link kind", text, LinkKinds()) }

// Link is one shared part made in an account directory.
type Link struct {
	Path   string   `json:"path"`   // in the account directory
	Target string   `json:"target"` // in the default directory, with its own links resolved
	Kind   LinkKind `json:"kind"`
}

// Receipt records what ax made for an account, so removal undoes exactly
// that and nothing of the user's.
type Receipt struct {
	Harness    string `json:"harness"`
	ID         string `json:"id"`
	Dir        string `json:"dir"`
	CreatedDir bool   `json:"created_dir"` // ax made Dir; false for an adopted one
	Links      []Link `json:"links,omitempty"`
}

// linker makes links; tests replace it to act as another system would.
type linker struct {
	symlink  func(target, path string) error
	junction func(target, path string) error
}

func systemLinker() linker { return linker{symlink: os.Symlink, junction: junction} }

func (m *Manager) receiptFile(harness, id string) string {
	return filepath.Join(m.stateDir, harness+"-"+id+".json")
}

// Receipt reads an account's receipt; ok is false when there is none.
func (m *Manager) Receipt(harness, id string) (receipt Receipt, ok bool, err error) {
	data, err := os.ReadFile(m.receiptFile(harness, id))
	if errors.Is(err, os.ErrNotExist) {
		return Receipt{}, false, nil
	}
	if err != nil {
		return Receipt{}, false, failure.File("read an account receipt", m.receiptFile(harness, id), err)
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return Receipt{}, false, failure.New("cannot read an account receipt", m.receiptFile(harness, id)+" is not valid JSON").Wrapping(err)
	}
	return receipt, true, nil
}

func (m *Manager) writeReceipt(r Receipt) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode an account receipt: %w", err)
	}
	path := m.receiptFile(r.Harness, r.ID)
	if err := writeAtomic(path, append(data, '\n'), 0o600); err != nil {
		return failure.File("write an account receipt", path, err)
	}
	return nil
}

// sharesFor picks the shared parts to link: the table's defaults, or the
// named ones; the parts a harness needs are always linked.
func sharesFor(a Adapter, names []string) ([]Share, error) {
	var all []string
	for _, s := range a.Share {
		all = append(all, s.Path)
	}
	wanted := map[string]bool{}
	for _, name := range names {
		// Names come lower-cased from the account.share setting, and parts
		// such as CLAUDE.md are not, so match without regard to case.
		i := slices.IndexFunc(all, func(path string) bool { return strings.EqualFold(path, strings.TrimSpace(name)) })
		if i < 0 {
			return nil, failure.UnknownValue(a.DisplayName()+" shared part", strings.TrimSpace(name), all)
		}
		wanted[all[i]] = true
	}
	var out []Share
	for _, s := range a.Share {
		if s.Mode == ShareAlways || (names == nil && s.Mode == ShareDefault) || wanted[s.Path] {
			out = append(out, s)
		}
	}
	return out, nil
}

// layout makes an account directory with mode 0700 and links the shared
// parts into it, recording each in the receipt as it goes so an interrupted
// add can be undone. Parts the default directory does not have are skipped.
func (m *Manager) layout(a Adapter, id, dir string, shares []Share) (Receipt, []string, []string, error) {
	receipt := Receipt{Harness: a.Name, ID: id, Dir: dir, CreatedDir: true}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return Receipt{}, nil, nil, failure.File("create the account directory", dir, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return Receipt{}, nil, nil, failure.New("cannot create the account directory", dir+" already exists").
				WithHint("ax account add %s NAME --adopt %s", a.Name, dir)
		}
		return Receipt{}, nil, nil, failure.File("create the account directory", dir, err)
	}
	if err := m.writeReceipt(receipt); err != nil {
		return receipt, nil, nil, err
	}
	var skipped, warnings []string
	defaultDir := a.DefaultDir(m.machine.Home)
	for _, share := range shares {
		source := filepath.Join(defaultDir, filepath.FromSlash(share.Path))
		target, err := filepath.EvalSymlinks(source)
		if errors.Is(err, os.ErrNotExist) {
			skipped = append(skipped, share.Path)
			continue
		}
		if err != nil {
			return receipt, skipped, warnings, failure.File("share "+share.Path, source, err)
		}
		link, err := m.link(target, filepath.Join(dir, filepath.FromSlash(share.Path)), share.Dir)
		if err != nil {
			return receipt, skipped, warnings, failure.File("share "+share.Path, link.Path, err)
		}
		if link.Kind == LinkCopy {
			warnings = append(warnings, "copied "+share.Path+" instead of linking it: Windows made no link, so changes to it are not shared")
		}
		receipt.Links = append(receipt.Links, link)
		if err := m.writeReceipt(receipt); err != nil {
			return receipt, skipped, warnings, err
		}
	}
	return receipt, skipped, warnings, nil
}

// link points path at target with one absolute link. Where Windows refuses
// symbolic links, a directory becomes a junction and a file a copy.
func (m *Manager) link(target, path string, dir bool) (Link, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Link{Path: path}, err
	}
	err := m.links.symlink(target, path)
	if err == nil {
		return Link{Path: path, Target: target, Kind: LinkSymlink}, nil
	}
	if m.machine.GOOS != "windows" {
		return Link{Path: path}, err
	}
	if dir {
		if junctionErr := m.links.junction(target, path); junctionErr != nil {
			return Link{Path: path}, errors.Join(err, junctionErr)
		}
		return Link{Path: path, Target: target, Kind: LinkJunction}, nil
	}
	if copyErr := copyFile(target, path); copyErr != nil {
		return Link{Path: path}, errors.Join(err, copyErr)
	}
	return Link{Path: path, Target: target, Kind: LinkCopy}, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

// unlayout removes what a receipt records: each link by itself first, so a
// junction is never followed into the shared directory, then the directory
// ax made, then the receipt.
func (m *Manager) unlayout(r Receipt, keepDir bool) error {
	var errs []error
	if !keepDir {
		for _, link := range r.Links {
			if err := os.Remove(link.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		if r.CreatedDir && len(errs) == 0 {
			if err := os.RemoveAll(r.Dir); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) == 0 {
		if err := os.Remove(m.receiptFile(r.Harness, r.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return failure.File("remove the account directory", r.Dir, err)
	}
	return nil
}

// Problem is something wrong with an account's layout.
type Problem struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	Hint string `json:"hint,omitempty"`
}

// checkLayout reports links that no longer lead where the receipt says.
func (m *Manager) checkLayout(r Receipt) []Problem {
	var problems []Problem
	if info, err := os.Stat(r.Dir); err != nil || !info.IsDir() {
		return []Problem{{Path: r.Dir, Why: "the account directory is missing", Hint: "ax account remove " + r.Harness + " " + r.ID}}
	}
	for _, link := range r.Links {
		if link.Kind == LinkCopy {
			continue
		}
		if _, err := os.Stat(link.Target); err != nil {
			problems = append(problems, Problem{Path: link.Path, Why: "it links to " + link.Target + ", which is gone"})
			continue
		}
		if !sameFile(link.Path, link.Target) {
			problems = append(problems, Problem{Path: link.Path, Why: "it no longer links to " + link.Target})
		}
	}
	return problems
}

func (l Link) owned() bool {
	if !matchesLinkKind(l) {
		return false
	}
	target, err := os.Readlink(l.Path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(l.Path), target)
	}
	return filepath.Clean(target) == filepath.Clean(l.Target)
}

func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

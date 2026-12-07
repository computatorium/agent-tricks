package project

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Package struct {
	Path      string         `json:"path"`
	Languages []LanguageSpec `json:"languages"`
	// Unreadable lists directories discovery could not read and skipped, as
	// paths relative to the scanned directory. Only the first package carries
	// the list, so the result says what it may be missing.
	Unreadable []string `json:"unreadable,omitempty"`
}

// Detect summarises the languages of dir. A failure is returned, never turned
// into "Generic": a project ax cannot read is not a generic project.
func Detect(dir, name string) ([]Language, error) {
	packages, err := Discover(dir, name)
	if err != nil {
		return nil, err
	}
	var out []Language
	seen := make(map[string]bool)
	for _, p := range packages {
		for _, l := range p.Languages {
			if !seen[l.Name] {
				out = append(out, l.summary())
				seen[l.Name] = true
			}
		}
	}
	return out, nil
}

func Discover(dir, name string) ([]Package, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	worktree := findWorktree(dir)
	list, err := registry(dir, worktree)
	if err != nil {
		return nil, err
	}
	if name != "" {
		var selected []LanguageSpec
		for item := range strings.SplitSeq(name, ",") {
			item = strings.TrimSpace(item)
			if item == "" || !safeLine(item) {
				return nil, fmt.Errorf("invalid language selection %q", item)
			}
			i := slices.IndexFunc(list, func(l LanguageSpec) bool { return matchesLanguage(l, item) })
			if i >= 0 {
				selected = append(selected, list[i])
			} else {
				selected = append(selected, LanguageSpec{Name: item})
			}
		}
		return []Package{{Path: ".", Languages: selected}}, nil
	}
	return scanPackages(dir, worktree, list)
}

func findWorktree(dir string) string {
	nearest := dir
	builtin, _ := builtinLanguages() // a decode failure leaves no markers; registry reports it
	markers := indexLanguages(builtin)
	for current := dir; ; current = filepath.Dir(current) {
		if info, err := os.Lstat(filepath.Join(current, ".git")); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return current
		}
		if nearest == dir && current != dir {
			if info, err := os.Lstat(filepath.Join(current, languagePath)); err == nil && info.Mode().IsRegular() {
				nearest = current
			} else if entries, err := os.ReadDir(current); err == nil {
				if found, _, _ := markers.inspect(entries); len(found) > 0 {
					nearest = current
				}
			}
		}
		if filepath.Dir(current) == current {
			return nearest
		}
	}
}

type markerGlob struct {
	pattern  string
	language int
}

type languageIndex struct {
	markers, extensions map[string][]int
	globs               []markerGlob
}

func indexLanguages(list []LanguageSpec) languageIndex {
	index := languageIndex{markers: make(map[string][]int), extensions: make(map[string][]int)}
	for i, l := range list {
		for _, marker := range l.Markers {
			if strings.ContainsAny(marker, "*?[") {
				index.globs = append(index.globs, markerGlob{marker, i})
			} else {
				index.markers[marker] = append(index.markers[marker], i)
			}
		}
		for _, ext := range l.Extensions {
			ext = strings.ToLower(ext)
			index.extensions[ext] = append(index.extensions[ext], i)
		}
	}
	return index
}

func (index languageIndex) inspect(entries []fs.DirEntry) (markers, sources map[int]bool, git bool) {
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" && (entry.IsDir() || entry.Type().IsRegular()) {
			git = true
		}
		if !entry.Type().IsRegular() {
			continue
		}
		for _, id := range index.markers[name] {
			if markers == nil {
				markers = make(map[int]bool)
			}
			markers[id] = true
		}
		for _, rule := range index.globs {
			if match, _ := filepath.Match(rule.pattern, name); match {
				if markers == nil {
					markers = make(map[int]bool)
				}
				markers[rule.language] = true
			}
		}
		for _, id := range index.extensions[strings.ToLower(filepath.Ext(name))] {
			if sources == nil {
				sources = make(map[int]bool)
			}
			sources[id] = true
		}
	}
	return markers, sources, git
}

// scan is one walk over a worktree, collecting the languages of each package.
type scan struct {
	root       *os.Root
	start      string
	index      languageIndex
	packages   map[string]map[int]bool
	unreadable []string
}

func scanPackages(dir, worktree string, list []LanguageSpec) ([]Package, error) {
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	start, err := filepath.Rel(worktree, dir)
	if err != nil {
		return nil, err
	}
	sc := &scan{root: root, start: start, index: indexLanguages(list), packages: make(map[string]map[int]bool)}
	owner := sc.markAncestors()
	if err := sc.walk(start, owner); err != nil {
		return nil, err
	}
	return sc.result(list)
}

// markAncestors records the packages that enclose the start directory and
// returns the nearest one, which owns the loose sources found below.
func (sc *scan) markAncestors() string {
	owner := sc.start
	for ancestor := filepath.Dir(sc.start); sc.start != "."; ancestor = filepath.Dir(ancestor) {
		entries, err := fs.ReadDir(sc.root.FS(), filepath.ToSlash(ancestor))
		if err != nil {
			sc.unreadable = append(sc.unreadable, relativeTo(sc.start, ancestor)) // skip it and say so
		} else if markers, _, _ := sc.index.inspect(entries); len(markers) != 0 {
			sc.packages[ancestor] = markers
			if owner == sc.start {
				owner = ancestor
			}
		}
		if ancestor == "." {
			break
		}
	}
	return owner
}

func (sc *scan) walk(path, inherited string) error {
	entries, err := fs.ReadDir(sc.root.FS(), filepath.ToSlash(path))
	if err != nil && path == sc.start {
		return err
	}
	if err != nil {
		sc.unreadable = append(sc.unreadable, relativeTo(sc.start, path)) // one unreadable directory must not hide every other package
		return nil
	}
	markers, sources, git := sc.index.inspect(entries)
	if path != sc.start && git {
		return nil
	}
	if len(markers) > 0 {
		sc.packages[path] = markers
		inherited = path
	}
	for id := range sources {
		if sc.packages[inherited] == nil {
			sc.packages[inherited] = make(map[int]bool)
		}
		sc.packages[inherited][id] = true
	}
	for _, entry := range entries {
		if entry.IsDir() && !ignoredDirectory(entry.Name()) {
			if err := sc.walk(filepath.Join(path, entry.Name()), inherited); err != nil {
				return err
			}
		}
	}
	return nil
}

func (sc *scan) result(list []LanguageSpec) ([]Package, error) {
	slices.Sort(sc.unreadable)
	if len(sc.packages) == 0 {
		return []Package{{Path: ".", Languages: []LanguageSpec{{Name: "Generic"}}, Unreadable: sc.unreadable}}, nil
	}
	var out []Package
	for path, found := range sc.packages {
		rel, err := filepath.Rel(sc.start, path)
		if err != nil {
			return nil, err
		}
		p := Package{Path: filepath.ToSlash(rel)}
		for id, l := range list {
			if found[id] {
				p.Languages = append(p.Languages, l)
			}
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Package) int { return strings.Compare(a.Path, b.Path) })
	out[0].Unreadable = sc.unreadable
	return out, nil
}

func relativeTo(start, path string) string {
	rel, err := filepath.Rel(start, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func ignoredDirectory(name string) bool {
	switch name {
	case "node_modules", "vendor", "target", "_build", "build", "dist", "__pycache__":
		return true
	}
	return strings.HasPrefix(name, ".")
}

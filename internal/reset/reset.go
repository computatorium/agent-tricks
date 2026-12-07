// Package reset clears a harness's memory, settings, plugins, caches and
// history while keeping it able to start (CLAUDE.md R4). Which paths belong to
// which category, and which the harness needs, is the table in table.go; every
// row names the source of that claim.
package reset

import (
	"agenttricks/internal/failure"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/enum"
)

// Category is a kind of harness data that can be cleared.
type Category string

const (
	CategoryMemory   Category = "memory"   // instructions and notes the agent keeps across sessions
	CategorySettings Category = "settings" // user preferences, keybindings, themes
	CategoryPlugins  Category = "plugins"  // plugins, extensions, skills and agents the user added
	CategoryCache    Category = "cache"    // downloads and scratch data the harness rebuilds
	CategoryHistory  Category = "history"  // transcripts, prompt history, checkpoints
)

// Categories lists every Category.
func Categories() []Category {
	return []Category{CategoryMemory, CategorySettings, CategoryPlugins, CategoryCache, CategoryHistory}
}

// ParseCategories parses a --what value; empty means every category.
func ParseCategories(text string) ([]Category, error) {
	list, err := enum.ParseList("reset category", text, Categories())
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return Categories(), nil
	}
	return list, nil
}

// Role says what the harness needs a path for.
type Role string

const (
	// RoleDisposable paths may be cleared; the harness recreates what it needs.
	RoleDisposable Role = "disposable"
	// RoleRequired paths hold state the harness needs to start or find its way.
	RoleRequired Role = "required"
	// RoleCredential paths hold login material; reset never touches them.
	RoleCredential Role = "credential"
)

// Source is how a table row's claim was checked.
type Source string

const (
	// SourceDocs means the vendor documents the path and what it holds.
	SourceDocs Source = "docs"
	// SourceObserved means the path exists on a real install and its
	// category is read from its name and contents, not from vendor docs.
	SourceObserved Source = "observed"
)

// OS is an operating system as GOOS names it.
type OS string

const (
	OSDarwin  OS = "darwin"
	OSLinux   OS = "linux"
	OSWindows OS = "windows"
)

// Env is the machine facts paths depend on. Tests build one over a temporary
// home so reset never reads the real one.
type Env struct {
	Home   string
	GOOS   OS
	Getenv func(string) string
}

// Entry is one row of a harness's table.
type Entry struct {
	Root     string // key into the harness's roots
	Path     string // relative to the root; may contain * wildcards
	Category Category
	Role     Role
	// Children clears what is inside the directory and keeps the directory,
	// skipping anything ax installed.
	Children bool
	// Sensitive marks a file that may hold credentials (an API key helper,
	// provider tokens). It is kept unless the user names its category.
	Sensitive bool
	// Except names path elements a wildcard match must leave alone.
	Except []string
	Source Source
	Note   string // why a required path is kept, or what clearing costs
}

// Harness is one harness's reset table.
type Harness struct {
	Name      string
	Roots     func(Env) map[string]string
	Entries   []Entry
	Processes []string // executable names that mean the harness is running
	// CommandLines are fragments of a command line that mean it is running,
	// for harnesses that run as a Node script or inside an Electron app.
	CommandLines []string
	Docs         []string // pages the Docs rows rely on
	// Unverified explains why no path is offered, when that is the case.
	Unverified string
}

// Item is one concrete path found on disk.
type Item struct {
	Harness  string   `json:"harness"`
	Path     string   `json:"path"`
	Category Category `json:"category"`
	Role     Role     `json:"role"`
	Size     int64    `json:"size"`
	Files    int      `json:"files"`
	Source   Source   `json:"source"`
	Note     string   `json:"note,omitempty"`
	// Sensitive paths may hold credentials; Preview keeps them unless asked.
	Sensitive bool `json:"sensitive,omitempty"`
}

// Plan is what a reset would do.
type Plan struct {
	Clear      []Item   `json:"clear"`
	Kept       []Item   `json:"kept"`
	Unverified []string `json:"unverified,omitempty"` // harnesses with nothing offered, with the reason
}

// Total returns the bytes the plan clears.
func (p Plan) Total() int64 {
	var total int64
	for _, item := range p.Clear {
		total += item.Size
	}
	return total
}

// PreviewOption changes how Preview selects paths.
type PreviewOption func(*previewOptions)

type previewOptions struct{ includeSensitive bool }

// IncludeSensitive selects files that may hold credentials (a settings file
// with an API key helper or provider tokens). Use it only when the user named
// the category explicitly; by default those files are kept.
func IncludeSensitive() PreviewOption { return func(o *previewOptions) { o.includeSensitive = true } }

// sensitiveNote is why a possibly credential-bearing file is kept.
const sensitiveNote = "may hold credentials (API key helper, tokens); kept unless you name the category, as in --what settings"

// Preview lists what clearing categories of the named harnesses would remove,
// and what is kept and why. Nothing is changed.
func Preview(env Env, names []string, categories []Category, opts ...PreviewOption) (Plan, error) {
	var po previewOptions
	for _, opt := range opts {
		opt(&po)
	}
	var plan Plan
	for _, name := range names {
		h, err := Lookup(name)
		if err != nil {
			return Plan{}, err
		}
		if h.Unverified != "" {
			plan.Unverified = append(plan.Unverified, h.Name+": "+h.Unverified)
			continue
		}
		roots := h.Roots(env)
		for _, entry := range h.Entries {
			items, err := expand(h, entry, roots)
			if err != nil {
				return Plan{}, err
			}
			for _, item := range items {
				selected := slices.Contains(categories, item.Category)
				switch {
				case item.Role != RoleDisposable:
					plan.Kept = append(plan.Kept, item)
				case item.Sensitive && !po.includeSensitive:
					if selected {
						item.Note = sensitiveNote
						plan.Kept = append(plan.Kept, item)
					}
				case selected:
					plan.Clear = append(plan.Clear, item)
				}
			}
		}
	}
	return plan, nil
}

// expand turns a row into the existing paths it names, each inside its root.
func expand(h Harness, e Entry, roots map[string]string) ([]Item, error) {
	root := roots[e.Root]
	if root == "" {
		return nil, nil
	}
	matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(e.Path)))
	if err != nil {
		return nil, fmt.Errorf("reset table %s %s: %w", h.Name, e.Path, err)
	}
	var items []Item
	for _, match := range matches {
		paths, err := targets(match, e)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			if !inside(root, path) {
				return nil, fmt.Errorf("reset table %s: %s is outside %s", h.Name, path, root)
			}
			size, files := measure(path)
			item := Item{Harness: h.Name, Path: path, Category: e.Category, Role: e.Role,
				Size: size, Files: files, Source: e.Source, Note: e.Note, Sensitive: e.Sensitive}
			if !contained(root, path) {
				// A link in the middle of the path leads out of the harness's
				// directory: report it, never clear through it.
				item.Role, item.Note = RoleRequired, "resolves outside "+root+" through a symbolic link"
			}
			items = append(items, item)
		}
	}
	return items, nil
}

// contained reports whether path, with every symbolic link in the directories
// above it resolved, still lies inside root. The last element is not resolved:
// a link there is cleared as a link.
func contained(root, path string) bool {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	realParent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	return inside(realRoot, filepath.Join(realParent, filepath.Base(path)))
}

// inside reports whether path is strictly below root: a table row must never
// select the root itself or escape it.
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Lookup finds a harness by name.
func Lookup(name string) (Harness, error) {
	for _, h := range Harnesses() {
		if h.Name == name {
			return h, nil
		}
	}
	names := make([]string, 0, len(Harnesses()))
	for _, h := range Harnesses() {
		names = append(names, h.Name)
	}
	return Harness{}, failure.UnknownValue("harness", name, append(names, "all"))
}

// Names lists every harness the table covers.
func Names() []string {
	var names []string
	for _, h := range Harnesses() {
		names = append(names, h.Name)
	}
	return names
}

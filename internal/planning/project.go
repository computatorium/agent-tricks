package planning

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/core"
)

// Stop sampling after this many recognized source files.
const projectFileCap = 2000

var skippedDirectories = []string{".git", "node_modules", "vendor", "target", "dist", "build", ".venv", "__pycache__"}

// languageExtensions maps a source extension to the language shown in the reason.
var languageExtensions = map[string]string{
	".go": "go", ".py": "python", ".js": "javascript", ".ts": "typescript", ".tsx": "typescript", ".rs": "rust",
	".java": "java", ".kt": "kotlin", ".c": "c", ".h": "c", ".cc": "c++", ".cpp": "c++", ".cs": "c#", ".rb": "ruby",
	".swift": "swift", ".php": "php",
}

// checkFiles are files whose presence says the project has a test or check command.
var checkFiles = []string{"Makefile", "go.mod", "package.json", "pyproject.toml", "Cargo.toml", "pom.xml", "build.gradle", "tox.ini", "justfile"}

// projectFacts reads the few facts the recommendation uses, without running
// any process.
func projectFacts(ctx context.Context, dir string, extraChecks bool) core.Project {
	project := core.Project{Git: insideGit(dir), Checks: extraChecks}
	for _, name := range checkFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			project.Checks = true
		}
	}
	counts := map[string]int{}
	// A walk error only makes the facts smaller; the recommendation still stands.
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return fs.SkipAll
		case err != nil:
			return fs.SkipDir
		case entry.IsDir() && path != dir && (slices.Contains(skippedDirectories, entry.Name()) || strings.HasPrefix(entry.Name(), ".")):
			return fs.SkipDir
		case entry.IsDir():
			return nil
		}
		if language, ok := languageExtensions[strings.ToLower(filepath.Ext(entry.Name()))]; ok {
			counts[language]++
			project.Files++
		}
		if project.Files >= projectFileCap {
			return fs.SkipAll
		}
		return nil
	})
	for language := range counts {
		project.Languages = append(project.Languages, language)
	}
	slices.SortFunc(project.Languages, func(a, b string) int { return cmp.Or(counts[b]-counts[a], strings.Compare(a, b)) })
	return project
}

// insideGit reports whether dir is in a Git work tree, by looking for .git
// upward, which covers worktrees and submodules where .git is a file.
func insideGit(dir string) bool {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

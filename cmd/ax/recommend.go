package main

import (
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
func projectFacts(dir string, extraChecks bool) core.Project {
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
	slices.SortFunc(project.Languages, func(a, b string) int { return counts[b] - counts[a] })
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

// recommend fills in the shape, and the workflow when none was named, for a
// plan or export asked for with no shape. It returns the recommendation to
// show, or nil when the person chose the shape or the command runs the plan.
func (a app) recommend(cmd string, shape, flow *string, task string, checks []string) *core.Recommendation {
	words := a.o.words
	shapeGiven := a.o.has("shape") || len(words) > 0 && core.LooksLikeShape(words[0])
	if shapeGiven || cmd == "run" || strings.TrimSpace(task) == "" {
		return nil
	}
	flowGiven := ""
	if a.o.has("workflow") || len(words) > 0 {
		flowGiven = *flow
	}
	rec := core.Recommend(task, projectFacts(a.dir, len(checks) != 0), flowGiven)
	*shape, *flow = rec.Shape, rec.Workflow
	if flowGiven != "" {
		*flow = flowGiven
		rec.Workflow = flowGiven
	}
	command := "ax " + a.acceptCommand(cmd) + " " + rec.Shape + " " + rec.Workflow
	command += " --project " + shellQuote(a.dir)
	if a.env != nil {
		if a.env.host != "" {
			command += " --host " + shellQuote(a.env.host)
		}
		if a.env.profile != "" {
			command += " --profile " + shellQuote(a.env.profile)
		}
	}
	destination := findIn(a.env.table, a.acceptCommand(cmd))
	for _, spec := range destination.flags {
		switch spec.name {
		case "check", "shape", "workflow", "goal":
			continue // already represented by the resolved shape, checks and task
		}
		for _, value := range a.o.values[spec.name] {
			command += " --" + spec.name
			if spec.value != "" {
				command += " " + shellQuote(value)
			}
		}
	}
	for _, check := range checks {
		command += " --check " + shellQuote(check)
	}
	rec.Accept = command + " -- " + shellQuote(task)
	return &rec
}

// acceptCommand is the command that carries a recommendation out: plan
// recommends what ax run would do; an export stays an export.
func (a app) acceptCommand(cmd string) string {
	if cmd == "expand" || a.o.has("existing-session") {
		return "expand"
	}
	return "run"
}

// shellQuote quotes text for a POSIX shell so the printed command can be pasted.
func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

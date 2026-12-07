package host

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// ConfigDirs lists the directories a harness keeps its configuration in, resolved from the
// environment the harness itself honours: the parent of its skills directory and the directories
// of its hook files. Other packages use it so none has to test for a harness by name.
func ConfigDirs(name string) ([]string, error) {
	a, err := lookup(name)
	if err != nil {
		return nil, err
	}
	p, err := integrationPaths(a, "")
	if err != nil {
		return nil, err
	}
	dirs := []string{filepath.Dir(p.dir)}
	if a.hooks != nil {
		if file, err := a.hooks.file(); err == nil && !slices.Contains(dirs, filepath.Dir(file)) {
			dirs = append(dirs, filepath.Dir(file))
		}
	}
	return dirs, nil
}

func integrationPaths(a adapter, home string) (integration, error) {
	var dir string
	if home == "" && a.envSkillDir != nil {
		dir = a.envSkillDir()
	}
	if home == "" && dir == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return integration{}, err
		}
	}
	if dir == "" {
		dir = a.skillDir(home)
	}
	return integrationAt(a, dir)
}

// integrationAt resolves symbolic links in the configuration directories (dotfile managers
// commonly link ~/.claude or ~/.config) and roots the integration at the nearest existing
// directory above all of its files, so the ownership checks below never cross a link.
func integrationAt(a adapter, dir string) (integration, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return integration{}, err
	}
	declared := map[string]string{filepath.Join(dir, "ax", "SKILL.md"): Skill() + a.skillNotes}
	if a.extraFiles != nil {
		maps.Copy(declared, a.extraFiles(dir))
	}
	dir, err = resolveExisting(dir)
	if err != nil {
		return integration{}, err
	}
	skill, files, linked, err := resolveDeclaredFiles(a, dir, declared)
	if err != nil {
		return integration{}, err
	}
	var legacy string
	if a.legacySkill != nil {
		if legacy, err = resolveAbove(a.legacySkill(dir), legacyLiteralParts); err != nil {
			return integration{}, err
		}
	}
	paths := slices.Collect(maps.Keys(files))
	if legacy != "" {
		paths = append(paths, legacy)
	}
	base, canonical, err := existingDirectory(commonAncestor(paths))
	if err != nil {
		return integration{}, err
	}
	relativeDir, err := filepath.Rel(base, dir)
	if err != nil {
		return integration{}, err
	}
	p := integration{
		base: base, canonical: canonical, dir: filepath.Join(canonical, relativeDir), files: make(map[string]string, len(files)),
		receiptKeys: make(map[string]string, len(files)), linked: map[string]string{},
	}
	if err := p.addFiles(files, linked, skill, dir); err != nil {
		return integration{}, err
	}
	p.manifest = filepath.Join(filepath.Dir(p.skill), ".ax-install.json")
	if legacy != "" {
		if p.legacySkill, err = filepath.Rel(base, legacy); err != nil {
			return integration{}, err
		}
	}
	return p, nil
}

// resolveDeclaredFiles resolves links in the directory of each declared file and returns the
// skill file's path with the files keyed by their resolved paths. linked names, for each file
// whose directory a link moved, the path it was declared at.
func resolveDeclaredFiles(a adapter, dir string, declared map[string]string) (skill string, files, linked map[string]string, err error) {
	skill = filepath.Join(dir, "ax", "SKILL.md")
	files, linked = map[string]string{}, map[string]string{}
	for path, contents := range declared {
		resolved, err := resolveExisting(filepath.Dir(path))
		if err != nil {
			return "", nil, nil, err
		}
		file := filepath.Join(resolved, filepath.Base(path))
		files[file] = contents
		if resolved != filepath.Clean(filepath.Dir(path)) {
			linked[file] = path
		}
	}
	if _, ok := files[skill]; !ok {
		files[skill] = Skill() + a.skillNotes
	}
	return skill, files, linked, nil
}

// addFiles records each file under its path relative to the base, and its receipt key relative to dir.
func (p *integration) addFiles(files, linked map[string]string, skill, dir string) error {
	for path, contents := range files {
		rel, err := filepath.Rel(p.base, path)
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			return fmt.Errorf("integration file %q falls outside %q", path, p.base)
		}
		key, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		p.files[rel] = contents
		p.receiptKeys[rel] = filepath.ToSlash(key)
		if declared, ok := linked[path]; ok {
			p.linked[rel] = declared
		}
		if path == skill {
			p.skill = rel
		}
	}
	return nil
}

// legacyLiteralParts is how many trailing parts of a legacy skill path stay unresolved: a
// legacy skills directory may itself be a compatibility link that must keep its own key.
const legacyLiteralParts = 4

func resolveAbove(path string, literal int) (string, error) {
	prefix, tail := path, ""
	for range literal {
		tail = filepath.Join(filepath.Base(prefix), tail)
		prefix = filepath.Dir(prefix)
	}
	resolved, err := resolveExisting(prefix)
	return filepath.Join(resolved, tail), err
}

// resolveExisting follows symbolic links in the part of path that exists.
func resolveExisting(path string) (string, error) {
	existing, tail := path, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			resolved, err := filepath.EvalSymlinks(existing)
			if err != nil {
				return "", fmt.Errorf("resolve %s: %w", existing, err)
			}
			return filepath.Join(resolved, tail), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return path, nil
		}
		tail = filepath.Join(filepath.Base(existing), tail)
		existing = parent
	}
}

func commonAncestor(paths []string) string {
	ancestor := filepath.Dir(paths[0])
	for _, path := range paths[1:] {
		for !below(path, ancestor) {
			parent := filepath.Dir(ancestor)
			if parent == ancestor {
				break // no shared directory, as on two Windows drives
			}
			ancestor = parent
		}
	}
	return ancestor
}

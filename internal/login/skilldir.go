package login

import (
	"fmt"
	"path/filepath"

	"agenttricks/internal/host"
)

// SkillDir is where the ax skill goes in an account directory, or "" for a
// harness whose accounts have no directory. Claude, Codex and Pi all read
// skills from a skills folder in their config directory.
func (a Adapter) SkillDir(accountDir string) string {
	if a.Env == "" || accountDir == "" {
		return ""
	}
	return filepath.Join(accountDir, "skills")
}

// removeSkill removes the ax skill installed in an account's directory, with
// any file the install put into the default directory through a shared
// link. It runs while the links still stand, so it finds what they reached.
// An account without a directory, or whose directory is gone, has nothing
// left to reach.
func removeSkill(account Account) error {
	a, err := Lookup(account.Harness)
	if err != nil {
		return err
	}
	dir := a.SkillDir(account.Dir)
	if dir == "" {
		return nil
	}
	// An install succeeds only at a path without links in it, so the resolved
	// path is the one it recorded; a skills folder that is not there holds no
	// skill, and a directory that is gone took its links with it.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	if _, err := (host.IntegrationLocation{Host: a.Name, Dir: resolved}).Remove(); err != nil {
		return fmt.Errorf("remove the ax skill from %s: %w", dir, err)
	}
	return nil
}

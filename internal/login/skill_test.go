package login

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/dirs"
	"agenttricks/internal/host"
)

const skillStage = "0102030405060708"

// skillBed has a Claude home whose ax skill is installed, and a manager whose
// receipts lie where the host integration looks for them.
type skillBed struct {
	*bed
	reviewer string
}

func newSkillBed(t *testing.T) skillBed {
	t.Helper()
	b := newBareSkillBed(t)
	if _, err := (host.IntegrationLocation{Host: "claude", Dir: b.path(".claude/skills")}).InstallForSetup(skillStage); err != nil {
		t.Fatalf("install the default skill: %v", err)
	}
	return b
}

// newBareSkillBed is a skill bed whose default directory has an agents
// folder of the user's own and no ax integration.
func newBareSkillBed(t *testing.T) skillBed {
	t.Helper()
	b := newBed(t, "linux")
	b.write(".claude/agents/mine.md", "mine")
	stateRoot := filepath.Join(b.home, "ax-state")
	t.Setenv(dirs.StateVariable, stateRoot)
	t.Setenv("HOME", b.home)
	t.Setenv("USERPROFILE", b.home)
	var err error
	if b.m, err = New(Options{Home: b.home, GOOS: "linux", User: "tester", Lookup: b.m.machine.Lookup, ConfigDir: filepath.Join(b.home, "config"),
		StateDir: filepath.Join(stateRoot, dirs.Accounts), ShimDir: filepath.Join(b.home, "shims"), Store: b.store, Run: b.processes}); err != nil {
		t.Fatal(err)
	}
	return skillBed{bed: b, reviewer: b.path(".claude/agents/ax-read-only-reviewer.md")}
}

// managed reports whether the integration remembers dir as one of its places.
func managed(t *testing.T, dir string) bool {
	t.Helper()
	locations, err := host.ManagedLocations("claude")
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(locations, func(l host.IntegrationLocation) bool { return l.Dir == dir })
}

// Without an ax integration in the default directory, nothing would own a
// file written there through an account's agents link, so none is written.
func TestSkillSkipsAFileTheDefaultDirectoryDoesNotOwn(t *testing.T) {
	b := newBareSkillBed(t)
	added := b.add("claude", "work")
	skills := filepath.Join(added.Account.Dir, "skills")
	_, skipped, err := host.IntegrationLocation{Host: "claude", Dir: skills}.InstallForAccount(skillStage)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(skipped, b.reviewer) {
		t.Errorf("skipped = %v, want %s", skipped, b.reviewer)
	}
	if _, err := os.Stat(b.reviewer); err == nil {
		t.Fatal("the reviewer was written into the default directory through the link")
	}
	if err := (host.IntegrationLocation{Host: "claude", Dir: skills}).CheckInstall(); err != nil {
		t.Errorf("the account's install does not check out: %v", err)
	}
	if _, err := b.m.Remove(context.Background(), RemoveRequest{Harness: "claude", Name: "work", Apply: true}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(b.path(".claude/agents")); len(entries) != 1 {
		t.Errorf("the default agents folder holds %d files, want only the user's", len(entries))
	}
	if managed(t, skills) {
		t.Error("the removed account's skill location is still remembered")
	}
}

// Removing an account, kept directory or not, and uninstalling remove its
// skill while the links stand, and leave the default directory's own.
func TestRemoveAndTeardownRemoveTheAccountSkill(t *testing.T) {
	for _, way := range []string{"remove", "remove --keep-dir", "teardown"} {
		t.Run(way, func(t *testing.T) {
			b := newSkillBed(t)
			added := b.add("claude", "work")
			skills := filepath.Join(added.Account.Dir, "skills")
			if err := b.install(added.Account.Dir); err != nil {
				t.Fatal(err)
			}
			var err error
			switch way {
			case "teardown":
				_, err = b.m.Teardown(context.Background(), TeardownRequest{Apply: true})
			default:
				_, err = b.m.Remove(context.Background(), RemoveRequest{Harness: "claude", Name: "work", KeepDir: way != "remove", Apply: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			if managed(t, skills) {
				t.Error("the account's skill location is still remembered")
			}
			if _, err := os.Stat(filepath.Join(skills, "ax", "SKILL.md")); err == nil {
				t.Error("the account's skill is left")
			}
			if _, err := os.Stat(b.reviewer); err != nil {
				t.Errorf("the default directory's reviewer went too: %v", err)
			}
		})
	}
}

func (b skillBed) install(account string) error {
	_, err := host.IntegrationLocation{Host: "claude", Dir: filepath.Join(account, "skills")}.InstallForSetup(skillStage)
	return err
}

func TestSkillInstallsIntoAnAccountWhoseLinkReachesTheDefaultReviewer(t *testing.T) {
	b := newSkillBed(t)
	added := b.add("claude", "work")
	if err := b.install(added.Account.Dir); err != nil {
		t.Fatalf("the skill was skipped: %v", err)
	}
	if _, err := os.Stat(filepath.Join(added.Account.Dir, "skills", "ax", "SKILL.md")); err != nil {
		t.Errorf("the skill is not in the account: %v", err)
	}
	if err := (host.IntegrationLocation{Host: "claude", Dir: filepath.Join(added.Account.Dir, "skills")}).RemoveForSetup(skillStage); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.reviewer); err != nil {
		t.Errorf("removing the account's skill removed the default account's reviewer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(added.Account.Dir, "skills", "ax", "SKILL.md")); err == nil {
		t.Error("the account's skill survives its removal")
	}
}

func TestSkillStillRefusesFilesAxCannotVouchFor(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, b skillBed) string // returns the account directory
	}{
		{"the reviewer differs", func(t *testing.T, b skillBed) string {
			if err := os.WriteFile(b.reviewer, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			return b.add("claude", "work").Account.Dir
		}},
		{"the link is not ax's", func(t *testing.T, b skillBed) string {
			dir := b.path("hand-made")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(b.path(".claude/agents"), filepath.Join(dir, "agents")); err != nil {
				t.Skipf("cannot make a symbolic link here: %v", err)
			}
			return dir
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newSkillBed(t)
			err := b.install(test.setup(t, b))
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Errorf("install = %v, want the refusal to overwrite", err)
			}
		})
	}
}

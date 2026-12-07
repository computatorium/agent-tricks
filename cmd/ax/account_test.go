package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sentinel stands for a login. No output and no error may ever hold it.
const sentinel = "sk-ant-oat01-SENTINEL-must-never-print"

func TestAccountAddMakesTheAccountLinksSkillLauncherAndSignsIn(t *testing.T) {
	b := newAccountBed(t)
	b.write(b.path(".claude/settings.json"), "{}")
	out := b.must("account", "add", "work")

	for _, want := range []string{"added work (Claude Code) in " + b.path(".claude-work"), "1 shared parts linked", "ax skill installed in " + b.path(".claude-work/skills"), "work is signed in as me@example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if len(b.skills) != 1 || b.skills[0] != b.path(".claude-work/skills") {
		t.Errorf("skill installed in %q", b.skills)
	}
	if len(b.signIns) != 1 {
		t.Fatalf("sign-ins = %d, want 1", len(b.signIns))
	}
	signIn := b.signIns[0]
	if want := []string{filepath.Join(b.bin, "claude"), "auth", "login"}; !slices.Equal(signIn.argv, want) {
		t.Errorf("sign-in ran %q, want the real claude program, not a launcher: %q", signIn.argv, want)
	}
	if envEntry(signIn.env, "CLAUDE_CONFIG_DIR") != "CLAUDE_CONFIG_DIR="+b.path(".claude-work") {
		t.Errorf("sign-in environment: %s", envEntry(signIn.env, "CLAUDE_CONFIG_DIR"))
	}
	shim := filepath.Join(os.Getenv("AX_STATE_DIR"), "shims", "claude-work")
	if target, err := os.Readlink(shim); err != nil || target != b.exe {
		t.Errorf("launcher %s -> %q, %v; want a link to ax", shim, target, err)
	}
	if !strings.Contains(out, "hint: ax account init zsh") {
		t.Errorf("a launcher directory off PATH needs the init hint:\n%s", out)
	}
}

func TestAccountAddWithoutLoginOrWithoutASignInCommandSaysWhatToDo(t *testing.T) {
	b := newAccountBed(t)
	out := b.must("account", "add", "work", "--no-login")
	if len(b.signIns) != 0 || !strings.Contains(out, "work is not signed in yet") || !strings.Contains(out, "hint: ax account login claude work") {
		t.Errorf("--no-login: sign-ins %d, output:\n%s", len(b.signIns), out)
	}
	out = b.must("account", "add", "agy", "personal")
	if len(b.signIns) != 0 || !strings.Contains(out, "Antigravity CLI has no sign-in command: sign in from agy") || !strings.Contains(out, "hint: agy") {
		t.Errorf("agy: sign-ins %d, output:\n%s", len(b.signIns), out)
	}
	if strings.Contains(out, "ax skill installed") {
		t.Errorf("agy has no account directory to put a skill in:\n%s", out)
	}
}

func TestAccountAddTreatsAFailedSkillAsAWarningAndAFailedSignInAsAnError(t *testing.T) {
	b := newAccountBed(t)
	b.skillErr = errors.New("integration file already exists at /x/agents/ax-read-only-reviewer.md")
	out := b.must("account", "add", "work")
	if !strings.Contains(out, "the ax skill is not in "+b.path(".claude-work/skills")+", so the account works without it") {
		t.Errorf("a skill that cannot be installed must be a warning:\n%s", out)
	}

	b.signErr = errors.New("exit status 1")
	lines := b.fails("account", "add", "home")
	wantFailure(t, lines, "cannot sign in home", "ax account login claude home")
	if list := b.must("account", "list"); !strings.Contains(list, "home") {
		t.Errorf("a failed sign-in must leave the account added:\n%s", list)
	}
}

func TestAccountAddReportsASkillFileLeftOut(t *testing.T) {
	b := newAccountBed(t)
	reviewer := b.path(".claude/agents/ax-read-only-reviewer.md")
	b.skillSkipped = []string{reviewer}
	out := b.must("account", "add", "work", "--no-login")
	if !strings.Contains(out, "not installed: "+reviewer) || !strings.Contains(out, "hint: ax install claude") {
		t.Errorf("a file the install left out must be reported:\n%s", out)
	}
}

func TestAccountAddAdoptsADirectoryAndNamesItFromItsEmail(t *testing.T) {
	b := newAccountBed(t)
	dir := filepath.Join(t.TempDir(), "elsewhere")
	b.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount":{"emailAddress":"jo@example.com"}}`)
	out := b.must("account", "add", "--adopt", dir, "--no-login")
	if !strings.Contains(out, "added jo (Claude Code) in "+dir) {
		t.Errorf("an adopted directory is named for the email's local part:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude.json")); err != nil {
		t.Errorf("adopting changed the directory: %v", err)
	}

	bare := filepath.Join(t.TempDir(), "bare")
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, b.fails("account", "add", "--adopt", bare), "cannot name the account in "+bare, "ax account add claude NAME --adopt "+bare)
}

func TestAccountShareSettingChoosesWhatIsLinked(t *testing.T) {
	b := newAccountBed(t)
	b.write(b.path(".claude/CLAUDE.md"), "memory")
	b.write(b.path(".claude/settings.json"), "{}")
	b.must("config", "set", "account.share", "claude.md")
	b.must("account", "add", "work", "--no-login")
	if _, err := os.Lstat(b.path(".claude-work/CLAUDE.md")); err != nil {
		t.Errorf("CLAUDE.md was not linked: %v", err)
	}
	if _, err := os.Lstat(b.path(".claude-work/settings.json")); err == nil {
		t.Error("settings.json was linked though account.share leaves it out")
	}
	b.must("config", "unset", "account.share")
	b.must("account", "add", "home", "--no-login")
	if _, err := os.Lstat(b.path(".claude-home/settings.json")); err != nil {
		t.Errorf("the default parts were not linked once the setting was empty: %v", err)
	}
	wantFailure(t, b.fails("config", "set", "account.share", "nothing-like-it"), `"nothing-like-it"`, "")
}

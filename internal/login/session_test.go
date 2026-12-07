package login

import (
	"os"
	"slices"
	"testing"
)

func TestSignInRunsTheRealProgramInTheAccountDirectory(t *testing.T) {
	b := newBed(t, "linux")
	real := b.program(b.path("bin"), "claude")
	b.program(b.m.shimDir, "claude") // the launcher must not answer for another account
	b.env["PATH"] = b.m.shimDir + string(os.PathListSeparator) + b.path("bin")
	b.add("claude", "work")

	session, err := b.m.SignIn("claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{real, "auth", "login"}; !slices.Equal(session.Argv, want) {
		t.Errorf("Argv = %q, want %q", session.Argv, want)
	}
	environ := session.Environ([]string{"PATH=x", "CLAUDE_CONFIG_DIR=/elsewhere"})
	if value, _ := envValue(environ, "CLAUDE_CONFIG_DIR"); value != b.path(".claude-work") {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want the account directory", value)
	}
	if kept, _ := envValue(environ, "PATH"); kept != "x" {
		t.Error("the rest of the environment changed")
	}

	out, err := b.m.SignOut("claude", "work")
	if err != nil || !slices.Equal(out.Argv[1:], []string{"auth", "logout"}) {
		t.Errorf("SignOut = %+v, %v", out, err)
	}
}

func TestSignInToTheDefaultAccountLeavesTheVariableUnset(t *testing.T) {
	b := newBed(t, "linux")
	b.program(b.path("bin"), "codex")
	b.env["PATH"] = b.path("bin")
	session, err := b.m.SignIn("codex", "default")
	if err != nil {
		t.Fatal(err)
	}
	environ := session.Environ([]string{"CODEX_HOME=/their/other", "KEEP=1"})
	if !slices.Equal(environ, []string{"KEEP=1"}) {
		t.Errorf("environment = %q, want CODEX_HOME removed so the default login is the one used", environ)
	}
}

func TestSignInErrors(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	b.env["PATH"] = b.path("nothing")

	_, err := b.m.SignIn("claude", "wrok")
	shaped(t, err, `unknown Claude Code account "wrok"`, "ax account use claude work")

	_, err = b.m.SignIn("claude", "work")
	shaped(t, err, "claude is not installed or not on PATH", "ax doctor")

	b.add("agy", "personal")
	_, err = b.m.SignIn("agy", "personal")
	shaped(t, err, "cannot sign in to personal", "ax account use agy personal")
	_, err = b.m.SignOut("agy", "personal")
	shaped(t, err, "cannot sign out of personal", "")
}

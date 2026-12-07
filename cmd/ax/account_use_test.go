package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/secret"
)

func TestAccountUseGlobalProjectAndShell(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")

	out := b.must("account", "use", "work")
	if !strings.Contains(out, "Claude Code uses work from the next launch") || !strings.Contains(out, `This shell only, now: eval "$(ax account use claude work --shell)"`) {
		t.Errorf("use work:\n%s", out)
	}

	shell := b.must("account", "use", "work", "--shell")
	if shell != "export AX_ACCOUNT_CLAUDE='work'\n" {
		t.Errorf("--shell must print only the statement, got %q", shell)
	}
	t.Setenv("SHELL", "/usr/bin/fish")
	if fish := b.must("account", "use", "claude", "work", "--shell"); fish != "set -gx AX_ACCOUNT_CLAUDE 'work'\n" {
		t.Errorf("fish: %q", fish)
	}

	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out = b.must("account", "use", "default", "--project", project)
	if !strings.Contains(out, "Claude Code uses default in "+project) {
		t.Errorf("--project DIR:\n%s", out)
	}
	cwd, _ := os.Getwd()
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	out = b.must("account", "use", "work", "--project")
	if !strings.Contains(out, "Claude Code uses work in "+cwd) {
		t.Errorf("a bare --project means the current project %s:\n%s", cwd, out)
	}

	var used login.Used
	if err := json.Unmarshal([]byte(b.must("account", "use", "work", "--json")), &used); err != nil || used.Scope != login.ScopeGlobal || used.Account.ID != "work" {
		t.Errorf("use --json = %+v, %v", used, err)
	}
}

func TestAccountUseEverywhereSwapsTheDefaultLoginAndRefusesWhileTheHarnessRuns(t *testing.T) {
	b := newAccountBed(t)
	b.write(b.path(".claude/.credentials.json"), sentinel+"-default")
	b.must("account", "add", "work", "--no-login")
	b.write(b.path(".claude-work/.credentials.json"), sentinel+"-work")

	b.running["claude"] = true
	lines := b.fails("account", "use", "work", "--everywhere")
	wantFailure(t, lines, "cannot switch Claude Code login", "quit claude, then ax account use claude work --everywhere")
	if got, _ := os.ReadFile(b.path(".claude/.credentials.json")); string(got) != sentinel+"-default" {
		t.Error("a refused switch changed the default login")
	}

	b.running["claude"] = false
	out := b.must("account", "use", "work", "--everywhere")
	if !strings.Contains(out, "Claude Code's default login is now work's, so IDE extensions and apps follow it") {
		t.Errorf("everywhere:\n%s", out)
	}
	if got, _ := os.ReadFile(b.path(".claude/.credentials.json")); string(got) != sentinel+"-work" {
		t.Errorf("the default login is %q, want work's", got)
	}
	if strings.Contains(out, "SENTINEL") {
		t.Errorf("a login leaked into output:\n%s", out)
	}

	wantFailure(t, b.fails("account", "use", "work", "--everywhere", "--shell"), "cannot combine --shell and --everywhere", "ax account use NAME --shell")
}

func (b *accountBed) agySignIn(login string) {
	b.store.entries[secret.Key{Service: "gemini", Account: "antigravity"}] = []byte(login)
}

func TestAccountUseOnAHarnessWithOneLoginSwitchesInPlace(t *testing.T) {
	b := newAccountBed(t)
	slot := secret.Key{Service: "gemini", Account: "antigravity"}
	b.agySignIn("login-of-default")
	b.must("account", "add", "agy", "personal", "--no-login")
	b.agySignIn("login-of-personal")
	b.must("account", "add", "agy", "second", "--no-login")
	b.agySignIn("login-of-second")

	out := b.must("account", "use", "agy", "personal")
	if !strings.Contains(out, "Antigravity CLI's default login is now personal's") {
		t.Errorf("agy use:\n%s", out)
	}
	if got := string(b.store.entries[slot]); got != "login-of-personal" {
		t.Errorf("the one place holds %q, want personal's login moved in", got)
	}
	wantFailure(t, b.fails("account", "use", "agy", "personal", "--shell"), "cannot use personal for one shell", "ax account use agy personal")

	b.running["agy"] = true
	wantFailure(t, b.fails("account", "use", "agy", "second"), "cannot switch Antigravity CLI login", "quit agy, then ax account use agy second")
}

func TestAccountRunStartsTheHarnessAsThatAccount(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	b.must("account", "run", "work", "--", "--resume", "abc")
	if len(b.execs) != 1 {
		t.Fatalf("starts = %d", len(b.execs))
	}
	got := b.execs[0]
	if got.binary != filepath.Join(b.bin, "claude") || !slices.Equal(got.argv, []string{"claude", "--resume", "abc"}) {
		t.Errorf("started %s %q", got.binary, got.argv)
	}
	if entry := envEntry(got.env, "CLAUDE_CONFIG_DIR"); entry != "CLAUDE_CONFIG_DIR="+b.path(".claude-work") {
		t.Errorf("environment: %s", entry)
	}
	b.must("account", "add", "agy", "personal", "--no-login")
	wantFailure(t, b.fails("account", "run", "agy", "personal"), "cannot run Antigravity CLI as personal", "ax account use agy personal")
}

func TestAccountInitPrintsOnlyTheLineAndMakesTheLaunchers(t *testing.T) {
	b := newAccountBed(t)
	shims := filepath.Join(os.Getenv("AX_STATE_DIR"), "shims")
	for _, test := range []struct {
		shell string
		want  string
	}{
		{"zsh", "export PATH='" + shims + "':\"$PATH\"\n"},
		{"BASH", "export PATH='" + shims + "':\"$PATH\"\n"},
		{"fish", "fish_add_path --global --move --prepend '" + shims + "'\n"},
		{"pwsh", "$env:PATH = '" + shims + "' + [IO.Path]::PathSeparator + $env:PATH\n"},
	} {
		if got := b.must("account", "init", test.shell); got != test.want {
			t.Errorf("init %s:\n got %q\nwant %q", test.shell, got, test.want)
		}
	}
	for _, name := range []string{"claude", "codex", "pi"} {
		if _, err := os.Lstat(filepath.Join(shims, name)); err != nil {
			t.Errorf("init did not make the %s launcher: %v", name, err)
		}
	}
	var line struct {
		Shell       string `json:"shell"`
		Line        string `json:"line"`
		StartupFile string `json:"startup_file"`
	}
	if err := json.Unmarshal([]byte(b.must("account", "init", "fish", "--json")), &line); err != nil || line.Shell != "fish" || line.StartupFile != "~/.config/fish/config.fish" || !strings.Contains(line.Line, shims) {
		t.Errorf("init --json = %+v, %v", line, err)
	}
	for _, home := range []string{".bashrc", ".zshrc", ".profile"} {
		if _, err := os.Stat(b.path(home)); err == nil {
			t.Errorf("ax created or edited %s", home)
		}
	}
}

func TestShimLaunchUsesTheSameDecisionAsAccountRun(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	b.must("account", "add", "home", "--no-login")
	b.must("account", "use", "home")
	t.Setenv("PATH", b.bin)

	if err := launchShim(login.Invocation{Harness: "claude"}, []string{"-p", "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := launchShim(login.Invocation{Harness: "claude", Account: "work"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(b.execs) != 2 {
		t.Fatalf("starts = %d", len(b.execs))
	}
	if entry := envEntry(b.execs[0].env, "CLAUDE_CONFIG_DIR"); entry != "CLAUDE_CONFIG_DIR="+b.path(".claude-home") || !slices.Equal(b.execs[0].argv, []string{"claude", "-p", "hi"}) {
		t.Errorf("claude started %q with %s", b.execs[0].argv, entry)
	}
	if entry := envEntry(b.execs[1].env, "CLAUDE_CONFIG_DIR"); entry != "CLAUDE_CONFIG_DIR="+b.path(".claude-work") {
		t.Errorf("claude-work did not force its account: %s", entry)
	}
	wantFailure(t, failure.Lines(launchShim(login.Invocation{Harness: "claude", Account: "gone"}, nil)), `unknown Claude Code account "gone"`, "")
}

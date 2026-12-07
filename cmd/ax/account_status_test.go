package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/login"
	"agenttricks/internal/secret"
)

func TestAccountListAndStatusShowTheSelectionAndCarryNoSecret(t *testing.T) {
	b := newAccountBed(t)
	b.write(b.path(".claude/.credentials.json"), sentinel)
	b.store.entries[secret.Key{Service: "elsewhere", Account: "x"}] = []byte(sentinel)
	b.must("account", "add", "work")
	b.must("account", "use", "work")

	list := b.must("account")
	lines := strings.Split(strings.TrimSpace(list), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "default") || !slices.Equal(strings.Fields(lines[1]), []string{"work", "me@example.com", "-", "signed-in", "selected"}) {
		t.Errorf("plain output must be one compact line per account, the selected one marked:\n%s", list)
	}
	if bare := b.must("account", "claude"); bare != list {
		t.Errorf("ax account claude differs from ax account list:\n%s\nvs\n%s", bare, list)
	}

	var listed []login.Listed
	if err := json.Unmarshal([]byte(b.must("account", "list", "--json")), &listed); err != nil || len(listed) != 2 || !listed[1].Selected || listed[1].Label != "me@example.com" {
		t.Errorf("list --json = %+v, %v", listed, err)
	}
	status := b.must("account", "status")
	for _, want := range []string{"Claude Code", "current  work (chosen with ax account use)", "cannot: Console sign-ins"} {
		if !strings.Contains(status, want) {
			t.Errorf("status lacks %q:\n%s", want, status)
		}
	}
	for _, text := range []string{list, status, b.must("account", "status", "--json"), b.must("account", "list", "all", "--json")} {
		if strings.Contains(text, sentinel) || strings.Contains(text, "SENTINEL") {
			t.Errorf("a login leaked into output:\n%s", text)
		}
	}
}

func TestAccountListAllNamesTheHarness(t *testing.T) {
	b := newAccountBed(t)
	out := b.must("account", "list", "all")
	for _, harness := range login.Names() {
		if !strings.Contains(out, harness+"  ") {
			t.Errorf("list all lacks the %s default account:\n%s", harness, out)
		}
	}
}

func TestAccountStatusReportsLauncherProblemsWithTheCommandThatFixesThem(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	shims := filepath.Join(os.Getenv("AX_STATE_DIR"), "shims")

	status := b.must("account", "status")
	if !strings.Contains(status, "the launcher directory is not on PATH, so claude will not pick an account") || !strings.Contains(status, "hint: ax account init zsh") {
		t.Errorf("a launcher directory off PATH:\n%s", status)
	}

	t.Setenv("PATH", shims+string(os.PathListSeparator)+b.bin)
	if ok := b.must("account", "status"); !strings.Contains(ok, "launchers are current and first on PATH") {
		t.Errorf("healthy launchers:\n%s", ok)
	}

	t.Setenv("PATH", b.bin+string(os.PathListSeparator)+shims)
	if shadowed := b.must("account", "status"); !strings.Contains(shadowed, "claude is found on PATH before the launcher directory") || !strings.Contains(shadowed, "move its line after your other PATH changes in ~/.zshrc") {
		t.Errorf("a real claude ahead of the launcher directory:\n%s", shadowed)
	}

	t.Setenv("PATH", shims)
	if err := os.Remove(filepath.Join(shims, "claude-work")); err != nil {
		t.Fatal(err)
	}
	if missing := b.must("account", "status"); !strings.Contains(missing, "the launcher claude-work is missing") {
		t.Errorf("a missing launcher:\n%s", missing)
	}
	var report accountReport
	if err := json.Unmarshal([]byte(b.must("account", "status", "--json")), &report); err != nil || report.Launchers.Shims["claude-work"] != login.ShimMissing || len(report.Problems) == 0 || report.Problems[0].Hint == "" {
		t.Errorf("status --json = %+v, %v", report, err)
	}
	if only := b.must("account", "status", "codex"); strings.Contains(only, "launcher") {
		t.Errorf("a harness with only its own account needs no launcher:\n%s", only)
	}
}

func TestAccountStatusShowsTheCannotNotesOfAHarnessWithOneLogin(t *testing.T) {
	b := newAccountBed(t)
	out := b.must("account", "status", "agy")
	if !strings.Contains(out, "cannot: Antigravity has one login per computer") {
		t.Errorf("status agy:\n%s", out)
	}
}

func TestAccountRecoversAnInterruptedSwitchBeforeEverySubcommand(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "list") // creates the state directory
	journal := filepath.Join(os.Getenv("AX_STATE_DIR"), "accounts", "swap-claude.json")
	b.write(journal, "{broken")
	for _, args := range [][]string{{"account"}, {"account", "status"}, {"account", "use", "default"}, {"account", "add", "x"}, {"account", "init", "zsh"}} {
		wantFailure(t, b.fails(args...), "cannot read the switch journal", "")
	}
}

func TestAccountErrorsFollowTheOneShape(t *testing.T) {
	b := newAccountBed(t)
	b.must("account", "add", "work", "--no-login")
	tests := []struct {
		name string
		args []string
		what string
		hint string
	}{
		{"unknown account offers the nearest", []string{"account", "use", "wrok"}, `unknown Claude Code account "wrok"`, "ax account use claude work"},
		{"unknown account on another harness", []string{"account", "use", "codex", "x"}, `unknown Codex account "x"`, "ax account list codex"},
		{"unknown subcommand offers the nearest", []string{"account", "ad", "x"}, `unknown subcommand "ad" of ax account`, "ax account add"},
		{"unknown harness offers the nearest", []string{"account", "list", "claud"}, `unknown account harness "claud"`, "ax account list claude"},
		{"a name that is no harness", []string{"account", "use", "wrk", "work"}, `unknown account harness "wrk"`, "ax account list"},
		{"too few words", []string{"account", "add"}, "cannot run ax account add", "ax account add [HARNESS] NAME"},
		{"too many words", []string{"account", "use", "claude", "work", "extra"}, "cannot run ax account use", "ax account use [HARNESS] NAME"},
		{"rename needs both names", []string{"account", "rename", "work"}, "cannot run ax account rename", "ax account rename [HARNESS] NAME NEW"},
		{"unknown shell", []string{"account", "init", "tcsh"}, `unknown shell "tcsh"`, "ax account init"},
		{"init needs a shell", []string{"account", "init"}, "cannot run ax account init", "ax account init bash|zsh|fish|pwsh"},
		{"unknown option", []string{"account", "list", "--jsno"}, "unknown option --jsno for ax account", "--json"},
		{"a name that cannot be an account", []string{"account", "add", "default"}, `cannot add an account named "default"`, ""},
		{"a taken name", []string{"account", "add", "work"}, `cannot add "work"`, "ax account list claude"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lines := b.fails(test.args...)
			wantFailure(t, lines, test.what, test.hint)
			if strings.Contains(strings.Join(lines, "\n"), "goroutine") {
				t.Errorf("a stack trace in %q", lines)
			}
		})
	}
}

func TestAccountJSONFailuresStayOffStandardOutput(t *testing.T) {
	b := newAccountBed(t)
	out, err := b.call("account", "status", "codx", "--json")
	if err == nil || out != "" {
		t.Errorf("a failing --json command wrote %q (err %v) to standard output", out, err)
	}
}

func TestAccountHelpListsEverySubcommandAndFlag(t *testing.T) {
	b := newAccountBed(t)
	help := b.must("help", "account")
	for _, action := range accountActions() {
		if !strings.Contains(help, string(action)) {
			t.Errorf("help account omits %s:\n%s", action, help)
		}
	}
	for _, want := range []string{"[--shell|--project|--everywhere]", "--adopt DIR", "--no-login", "--apply", "--keep-dir", "--json"} {
		if !strings.Contains(help, want) {
			t.Errorf("help account omits %q", want)
		}
	}
}

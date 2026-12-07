package login

import (
	"strings"
	"testing"
)

func TestInitSnippetPutsTheLauncherDirectoryFirstForEachShell(t *testing.T) {
	const plain = "/home/u/.local/state/ax/shims"
	const awkward = `/Users/me/Library/Application Support/ax's/$HOME/shims`
	tests := []struct {
		shell Shell
		dir   string
		want  string
	}{
		{ShellBash, plain, `export PATH='/home/u/.local/state/ax/shims':"$PATH"`},
		{ShellZsh, plain, `export PATH='/home/u/.local/state/ax/shims':"$PATH"`},
		{ShellFish, plain, `fish_add_path --global --move --prepend '/home/u/.local/state/ax/shims'`},
		{ShellPwsh, `C:\Users\me\AppData\Roaming\ax\state\shims`, `$env:PATH = 'C:\Users\me\AppData\Roaming\ax\state\shims' + [IO.Path]::PathSeparator + $env:PATH`},
		{ShellBash, awkward, `export PATH='/Users/me/Library/Application Support/ax'\''s/$HOME/shims':"$PATH"`},
		{ShellFish, awkward, `fish_add_path --global --move --prepend '/Users/me/Library/Application Support/ax\'s/$HOME/shims'`},
		{ShellPwsh, `C:\it's`, `$env:PATH = 'C:\it''s' + [IO.Path]::PathSeparator + $env:PATH`},
	}
	for _, test := range tests {
		got := InitSnippet(test.shell, test.dir)
		if got != test.want {
			t.Errorf("%s %q:\n got %s\nwant %s", test.shell, test.dir, got, test.want)
		}
		if strings.Contains(got, "\n") {
			t.Errorf("%s: the snippet must be one line: %q", test.shell, got)
		}
	}
}

func TestAssignmentSetsAVariableForEachShell(t *testing.T) {
	tests := []struct {
		shell Shell
		want  string
	}{
		{ShellBash, `export AX_ACCOUNT_CLAUDE='o'\''clock'`},
		{ShellZsh, `export AX_ACCOUNT_CLAUDE='o'\''clock'`},
		{ShellFish, `set -gx AX_ACCOUNT_CLAUDE 'o\'clock'`},
		{ShellPwsh, `$env:AX_ACCOUNT_CLAUDE = 'o''clock'`},
	}
	for _, test := range tests {
		if got := test.shell.Assignment("AX_ACCOUNT_CLAUDE", "o'clock"); got != test.want {
			t.Errorf("%s: got %s want %s", test.shell, got, test.want)
		}
	}
}

func TestParseShellListsTheValidOnes(t *testing.T) {
	for _, name := range []string{"bash", " ZSH ", "Fish", "pwsh"} {
		if _, err := ParseShell(name); err != nil {
			t.Errorf("ParseShell(%q) = %v", name, err)
		}
	}
	_, err := ParseShell("tcsh")
	shaped(t, err, `unknown shell "tcsh"`, "")
	if !strings.Contains(err.Error(), "bash, zsh, fish, pwsh") {
		t.Errorf("error %q does not list the valid shells", err)
	}
}

func TestDetectShell(t *testing.T) {
	tests := []struct {
		shellVar string
		goos     string
		want     Shell
		ok       bool
	}{
		{"/bin/zsh", "darwin", ShellZsh, true},
		{"/usr/bin/fish", "linux", ShellFish, true},
		{`C:\Program Files\PowerShell\7\pwsh.exe`, "windows", ShellPwsh, true},
		{"/usr/bin/powershell", "linux", ShellPwsh, true},
		{"/bin/tcsh", "linux", "", false},
		{"", "linux", "", false},
		{"", "windows", ShellPwsh, true},
	}
	for _, test := range tests {
		lookup := func(name string) (string, bool) { return test.shellVar, test.shellVar != "" && name == "SHELL" }
		got, ok := DetectShell(lookup, test.goos)
		if got != test.want || ok != test.ok {
			t.Errorf("DetectShell(%q, %s) = %q, %v; want %q, %v", test.shellVar, test.goos, got, ok, test.want, test.ok)
		}
	}
}

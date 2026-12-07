package login

import (
	"path/filepath"
	"strings"

	"agenttricks/internal/enum"
)

// Shell is a command line ax can print one line for. ax never edits a
// shell's startup files: it prints the line and the user adds it.
type Shell string

const (
	ShellBash Shell = "bash"
	ShellZsh  Shell = "zsh"
	ShellFish Shell = "fish"
	ShellPwsh Shell = "pwsh"
)

// Shells lists every Shell.
func Shells() []Shell { return []Shell{ShellBash, ShellZsh, ShellFish, ShellPwsh} }

// ParseShell parses a Shell name.
func ParseShell(text string) (Shell, error) { return enum.Parse("shell", text, Shells()) }

// DetectShell guesses the user's shell from $SHELL, or PowerShell on Windows
// where $SHELL is usually absent. ok is false when it cannot tell.
func DetectShell(lookup func(string) (string, bool), goos string) (shell Shell, ok bool) {
	if path, found := lookup("SHELL"); found && path != "" {
		name := strings.TrimSuffix(strings.ToLower(filepath.Base(strings.ReplaceAll(path, `\`, "/"))), ".exe")
		if name == "powershell" {
			name = string(ShellPwsh)
		}
		if parsed, err := ParseShell(name); err == nil {
			return parsed, true
		}
		return "", false
	}
	if goos == "windows" {
		return ShellPwsh, true
	}
	return "", false
}

// StartupFile is where a person adds a line so every new session of the
// shell runs it. ax prints the line; it never edits this file.
func (s Shell) StartupFile() string {
	switch s {
	case ShellZsh:
		return "~/.zshrc"
	case ShellFish:
		return "~/.config/fish/config.fish"
	case ShellPwsh:
		return "$PROFILE"
	}
	return "~/.bashrc"
}

// InitSnippet is the one line that puts the launcher directory first on
// PATH, so claude, codex and pi start through ax and pick the account.
func InitSnippet(shell Shell, shimDir string) string {
	switch shell {
	case ShellFish:
		return "fish_add_path --global --move --prepend " + shell.quote(shimDir)
	case ShellPwsh:
		return "$env:PATH = " + shell.quote(shimDir) + " + [IO.Path]::PathSeparator + $env:PATH"
	}
	return "export PATH=" + shell.quote(shimDir) + `:"$PATH"`
}

// Assignment is the statement that sets an environment variable in the
// shell, for eval "$(ax account use NAME --shell)".
func (s Shell) Assignment(name, value string) string {
	switch s {
	case ShellFish:
		return "set -gx " + name + " " + s.quote(value)
	case ShellPwsh:
		return "$env:" + name + " = " + s.quote(value)
	}
	return "export " + name + "=" + s.quote(value)
}

// Eval wraps a command so the shell runs the statements it prints, which is
// how ax account use --shell reaches the current shell.
func (s Shell) Eval(command string) string {
	switch s {
	case ShellFish:
		return command + " | source"
	case ShellPwsh:
		return command + " | Invoke-Expression"
	}
	return `eval "$(` + command + `)"`
}

// quote writes text as one literal word of the shell: single-quoted, so a
// path with spaces, $ or a backtick means itself.
func (s Shell) quote(text string) string {
	switch s {
	case ShellFish:
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
	case ShellPwsh:
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

package host

import (
	"os"
	"path/filepath"
)

func claudeConfigDir() (string, error) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	return homeSubdir(".claude")
}

func codexConfigDir() (string, error) {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir, nil
	}
	return homeSubdir(".codex")
}

func cursorHookDir() (string, error) {
	if dir := os.Getenv("CURSOR_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	return homeSubdir(".cursor")
}

// piAgentDir is where Pi keeps its user files; ax's extension reads ax-hooks.json from it.
func piAgentDir() (string, error) {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir, nil
	}
	return homeSubdir(filepath.Join(".pi", "agent"))
}

// opencodeConfigDir is where OpenCode keeps its user files, matching the skill directory ax
// installs into; ax's plugin reads ax-hooks.json from it.
func opencodeConfigDir() (string, error) {
	if dir := os.Getenv("OPENCODE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "opencode"), nil
	}
	return homeSubdir(filepath.Join(".config", "opencode"))
}

// copilotHooksDir is the user-level hook directory of the Copilot harness.
func copilotHooksDir() (string, error) {
	if dir := os.Getenv("COPILOT_HOME"); dir != "" {
		return filepath.Join(dir, "hooks"), nil
	}
	return homeSubdir(filepath.Join(".copilot", "hooks"))
}

func homeSubdir(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, name), nil
}

func hookFile(dir func() (string, error), name string) func() (string, error) {
	return func() (string, error) {
		base, err := dir()
		return filepath.Join(base, name), err
	}
}

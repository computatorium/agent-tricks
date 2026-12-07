package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"agenttricks/internal/hook"
)

// Zed, VS Code and Hermes are detected and receive the ax skill. None has a fresh-session mode
// ax could verify, so RunNote says so plainly (R1) and the run flags stay off.

const (
	zedRunNote    = "Zed has no documented headless agent command, so ax cannot start worker sessions there"
	vscodeRunNote = "VS Code has no documented headless Copilot agent command, so ax cannot start worker sessions there"
	hermesRunNote = "Hermes has hermes -z for one-shot runs, but no verified read-only or file-scoped mode, so ax does not start workers there yet"
)

func zedAdapter() adapter {
	return adapter{
		Info: Info{
			Name:         "zed",
			DisplayName:  "Zed",
			Binary:       "zed",
			Description:  "Zed agent panel with the ax skill",
			SkillCommand: "@-mention the ax skill in the agent panel",
			RunNote:      zedRunNote,
		},
		locate:   locateFirst("zed", "zeditor"),
		desktop:  desktopApp("/Applications/Zed.app", "~/Applications/Zed.app", "~/AppData/Local/Programs/Zed/Zed.exe"),
		skillDir: func(home string) string { return filepath.Join(home, ".agents", "skills") },
		hookNote: "Zed documents no hook mechanism: its agent docs (zed.dev/docs/ai/agent-settings, zed.dev/docs/ai/external-agents) mention none, and lifecycle hooks exist only as an unshipped feature request (github.com/zed-industries/zed/discussions/57943). Checked 2026-11-19.",
	}
}

const vscodeHookNote = "VS Code runs hooks through its Copilot harness: ax writes ~/.copilot/hooks/ax.json, or $COPILOT_HOME/hooks/ax.json, using the powershell field on Windows (code.visualstudio.com/docs/agent-customization/hooks and docs.github.com/en/copilot/reference/hooks-reference, checked 2026-12-07). Hooks run only when Copilot is the session target. input-needed is unavailable because the permissionRequest and notification events are Copilot CLI only."

func vscodeAdapter() adapter {
	return vscodeAdapterFor(runtime.GOOS)
}

func vscodeAdapterFor(goos string) adapter {
	a := vscodeBase()
	a.hooks = &hookSpec{
		file:       hookFile(copilotHooksDir, "ax.json"),
		layout:     flatEntries,
		powershell: goos == "windows",
		native: map[hook.Event]string{
			hook.EventSessionStart: "sessionStart", hook.EventSessionEnd: "sessionEnd", hook.EventPrompt: "userPromptSubmitted",
			hook.EventStop: "agentStop", hook.EventTool: "postToolUse", hook.EventSubagentStop: "subagentStop", hook.EventCompact: "preCompact",
		},
		note: vscodeHookNote,
	}
	return a
}

func vscodeBase() adapter {
	return adapter{
		Info: Info{
			Name:         "vscode",
			DisplayName:  "VS Code",
			Binary:       "code",
			Description:  "VS Code Copilot agent with the ax skill",
			SkillCommand: "/ax in Copilot chat",
			RunNote:      vscodeRunNote,
		},
		desktop: desktopApp("/Applications/Visual Studio Code.app", "~/Applications/Visual Studio Code.app",
			"~/AppData/Local/Programs/Microsoft VS Code/Code.exe", "/usr/share/code/code"),
		skillDir: func(home string) string { return filepath.Join(home, ".copilot", "skills") },
	}
}

func hermesAdapter() adapter {
	return adapter{
		Info: Info{
			Name:         "hermes",
			DisplayName:  "Hermes",
			Binary:       "hermes",
			Description:  "Hermes Agent with the ax skill",
			SkillCommand: "ask Hermes to use the ax skill",
			RunNote:      hermesRunNote,
		},
		skillDir: hermesSkillDir,
		envSkillDir: func() string {
			if dir := os.Getenv("HERMES_HOME"); filepath.IsAbs(dir) {
				return filepath.Join(dir, "skills")
			}
			return ""
		},
		hookNote: "Hermes documents shell hooks as a hooks: block in ~/.hermes/config.yaml, and each new event and command pair asks you to approve it on first use (hermes-agent.nousresearch.com/docs/user-guide/features/hooks, checked 2026-11-19). Hooks stay off: ax does not edit YAML it cannot restore byte for byte, and the page gives no complete list of event names for shell hooks.",
	}
}

// hermesSkillDir prefers ~/.hermes and falls back to the Windows default %LOCALAPPDATA%\hermes
// (hermes-agent.nousresearch.com docs, checked 2026-11-18) when only that exists.
func hermesSkillDir(home string) string {
	dir := filepath.Join(home, ".hermes")
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		alt := filepath.Join(local, "hermes")
		if _, err := os.Stat(dir); err != nil {
			if _, altErr := os.Stat(alt); altErr == nil {
				dir = alt
			}
		}
	}
	return filepath.Join(dir, "skills")
}

func locateFirst(names ...string) func() (string, error) {
	return func() (string, error) {
		var err error
		for _, name := range names {
			var path string
			if path, err = exec.LookPath(name); err == nil {
				return path, nil
			}
		}
		return "", err
	}
}

// desktopApp reports the first existing application path. A leading ~/ means the home directory.
func desktopApp(candidates ...string) func() string {
	return func() string {
		home, _ := os.UserHomeDir() // an unknown home only drops the ~/ candidates
		for _, candidate := range candidates {
			if len(candidate) > 2 && candidate[:2] == "~/" {
				if home == "" {
					continue
				}
				candidate = filepath.Join(home, filepath.FromSlash(candidate[2:]))
			}
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
		return ""
	}
}

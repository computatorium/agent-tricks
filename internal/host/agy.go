package host

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

//go:embed assets/agy/chat.md
var agyChat string

const agyReviewerName = "ax-read-only-reviewer"

//go:embed assets/agy/reviewer.md
var agyReviewer string

// agyHookNote records why hooks stay off although Antigravity documents a format
// (antigravity.google/docs/hooks?tab=cli, checked 2026-11-19: ~/.gemini/config/hooks.json, hook name to events
// SessionStart, Stop, PreInvocation, PostInvocation, PreToolUse, PostToolUse).
const agyHookNote = "Antigravity CLI documents ~/.gemini/config/hooks.json (antigravity.google/docs/hooks?tab=cli, checked 2026-11-19) but hooks stay off: it has no prompt, session end or input-needed event; its input uses conversationId, workspacePaths and lastUserInput, which ax hook run does not read yet; and ax's own agy workers refuse to start while any hook is enabled, so ax cannot switch hooks on without breaking ax run."

func agyAdapter() adapter {
	return adapter{
		Info: Info{
			Name:         "agy",
			DisplayName:  "Antigravity CLI",
			Provider:     "google",
			SessionEnv:   []string{"ANTIGRAVITY_SESSION_ID"},
			Binary:       "agy",
			Description:  "Fresh Antigravity CLI sessions with read-only file access",
			SkillCommand: "/ax",
			Model:        true,
			Effort:       true,
			ReadOnly:     true,
		},
		models:    roleModels{byEffort: "google/gemini-3.8-flash-"},
		build:     buildAGY,
		preflight: preflightAGY,
		skillDir:  agySkillDir,
		extraFiles: func(skillDir string) map[string]string {
			geminiDir := filepath.Dir(filepath.Dir(skillDir))
			return map[string]string{
				filepath.Join(geminiDir, "config", "agents", agyReviewerName+".md"): agyReviewer,
			}
		},
		skillNotes: agyChat,
		legacySkill: func(skillDir string) string {
			return filepath.Join(filepath.Dir(filepath.Dir(skillDir)), "antigravity-cli", "skills", "ax", "SKILL.md")
		},
		hookNote: agyHookNote,
	}
}

func agyConfigDir(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

func agySkillDir(home string) string {
	current := filepath.Join(home, ".gemini", "config", "skills")
	legacy := filepath.Join(agyConfigDir(home), "skills")
	legacyAX := filepath.Join(legacy, "ax")
	currentAX := filepath.Join(current, "ax")
	if info, err := os.Lstat(currentAX); !errors.Is(err, os.ErrNotExist) {
		if err != nil || !info.IsDir() {
			return current
		}
		entries, err := os.ReadDir(currentAX)
		if err != nil || len(entries) != 0 {
			return current
		}
	}
	for _, dir := range []string{legacy, legacyAX} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return current
		}
	}
	entries, _ := os.ReadDir(legacyAX)
	for _, entry := range entries {
		name := entry.Name()
		if name == "SKILL.md" || name == ".ax-install.json" || strings.HasPrefix(name, ".ax-stage-") {
			return legacy
		}
	}
	return current
}

func normalizeAGYReceipt(p integration, receipt *installation) bool {
	if p.legacySkill == p.skill {
		return true
	}
	const oldReviewer = "../../config/agents/" + agyReviewerName + ".md"
	const reviewer = "../agents/" + agyReviewerName + ".md"
	if digest, ok := receipt.SHA256[oldReviewer]; ok {
		if _, duplicate := receipt.SHA256[reviewer]; duplicate {
			return false
		}
		delete(receipt.SHA256, oldReviewer)
		receipt.SHA256[reviewer] = digest
	}
	legacyAX := filepath.Join(p.canonical, filepath.Dir(p.legacySkill))
	legacySkills := filepath.Dir(legacyAX)
	dirs := receipt.Dirs[:0]
	for _, dir := range receipt.Dirs {
		switch dir {
		case legacyAX:
			dir = filepath.Join(p.canonical, filepath.Dir(p.skill))
		case legacySkills, filepath.Dir(legacySkills):
			continue
		}
		dirs = append(dirs, dir)
	}
	receipt.Dirs = dirs
	return true
}

func buildAGY(request Request) (Invocation, error) {
	if request.Provider != "" && request.Provider != "google" {
		return Invocation{}, unsupportedProvider("Antigravity CLI", request.Provider, "Google-hosted")
	}
	if err := checkEffort("Antigravity CLI", request.Effort, agyEfforts); err != nil {
		return Invocation{}, err
	}
	settings, err := agySessionSettings(true)
	if err != nil {
		return Invocation{}, err
	}
	prompt, err := json.Marshal(agyPrompt{
		Event:   "user",
		Message: agyMessage{Content: request.Prompt},
	})
	if err != nil {
		return Invocation{}, err
	}
	args := append(agyArgs(request, settings), "--disable-slash-commands",
		"--input-format", "stream-json", "--output-format", "stream-json")
	return Invocation{
		Args:  args,
		Stdin: string(prompt) + "\n",
		Decode: func(input io.Reader, output io.Writer) error {
			return decodeAGYOutput(input, output, request, settings.ToolPermission)
		},
	}, nil
}

type agyPrompt struct {
	Event   string     `json:"event"`
	Message agyMessage `json:"message"`
}

type agyMessage struct {
	Content string `json:"content"`
}

type agyPermissions struct {
	Allow []string `json:"allow"`
	Ask   []string `json:"ask"`
	Deny  []string `json:"deny"`
}

type agySettings struct {
	AgentMode               string         `json:"agentMode"`
	ToolPermission          string         `json:"toolPermission"`
	AllowNonWorkspaceAccess bool           `json:"allowNonWorkspaceAccess"`
	DisableSlashCommands    bool           `json:"disableSlashCommands"`
	Permissions             agyPermissions `json:"permissions"`
}

func agySessionSettings(disableSlash bool) (agySettings, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return agySettings{}, err
	}
	var existing agySettings
	path := filepath.Join(agyConfigDir(home), "settings.json")
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &existing); err != nil {
			return agySettings{}, fmt.Errorf("decode Antigravity settings: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return agySettings{}, fmt.Errorf("read Antigravity settings: %w", err)
	}
	settings := agySettings{
		ToolPermission:       "request-review",
		DisableSlashCommands: disableSlash,
		Permissions: agyPermissions{
			Allow: []string{},
			Ask:   existing.Permissions.Ask,
			Deny:  existing.Permissions.Deny,
		},
	}
	if existing.ToolPermission == "strict" {
		settings.ToolPermission = "strict"
	}
	settings.Permissions.Deny = append(settings.Permissions.Deny,
		"write_file(*)", "command(*)", "read_url(*)", "execute_url(*)", "download_url(*)", "mcp(*)")
	return settings, nil
}

func agyArgs(request Request, settings agySettings) []string {
	raw, _ := json.Marshal(settings)
	args := []string{"--sandbox", "--settings", string(raw)}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.Effort != "" {
		args = append(args, "--effort", request.Effort)
	}
	return args
}

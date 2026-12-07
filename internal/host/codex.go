package host

import (
	"agenttricks/internal/failure"
	"agenttricks/internal/hook"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"agenttricks/internal/process"
)

//go:embed assets/codex/chat.md
var codexChat string

const codexOpenAIProvider = `model_provider="openai"`

var codexToolRestrictions = []string{
	"--disable", "hooks", "--disable", "apps", "--disable", "plugins",
	"--disable", "skill_mcp_dependency_install",
}

func codexAdapter() adapter {
	return adapter{
		Info: Info{
			Name:           "codex",
			DisplayName:    "Codex",
			Provider:       "openai",
			SessionEnv:     []string{"CODEX_THREAD_ID"},
			Binary:         "codex",
			Description:    "Codex CLI fresh non-interactive sessions on the OpenAI route",
			SkillCommand:   "/skills → List skills → ax, or $ax",
			Model:          true,
			Effort:         true,
			ReadOnly:       true,
			WorkspaceWrite: true,
		},
		models:    roleModels{budget: "luna@latest"},
		build:     codexInvocation,
		preflight: preflightCodex,
		restrict:  restrictCodexTools,
		skillDir: func(home string) string {
			return filepath.Join(home, ".codex", "skills")
		},
		envSkillDir: func() string {
			if home := os.Getenv("CODEX_HOME"); home != "" {
				return filepath.Join(home, "skills")
			}
			return ""
		},
		skillNotes: codexChat,
		hooks: &hookSpec{
			file:   hookFile(codexConfigDir, "hooks.json"),
			layout: matcherGroups,
			native: map[hook.Event]string{
				hook.EventSessionStart: "SessionStart", hook.EventSessionEnd: "SessionEnd", hook.EventPrompt: "UserPromptSubmit",
				hook.EventStop: "Stop", hook.EventInputNeeded: "PermissionRequest", hook.EventTool: "PostToolUse",
				hook.EventSubagentStop: "SubagentStop", hook.EventCompact: "PreCompact",
			},
			note: "Codex hooks.json (learn.chatgpt.com/docs/hooks, checked 2026-11-18). Codex asks you to review and trust new hooks with /hooks before they run.",
		},
	}
}

func codexInvocation(request Request) (Invocation, error) {
	if request.Provider != "" && request.Provider != "openai" {
		return Invocation{}, unsupportedProvider("Codex", request.Provider, "openai")
	}

	sandbox := "workspace-write"
	if request.ReadOnly {
		sandbox = "read-only"
	}
	args := []string{
		"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--color", "never",
		"--sandbox", sandbox, "-c", `approval_policy="never"`, "-c", codexOpenAIProvider,
		"-c", "agents.enabled=false",
		"-c", "memories.use_memories=false", "-c", "memories.generate_memories=false",
	}
	args = append(args, codexToolRestrictions...)
	if request.ReadOnly {
		args = append(args, "-c", `web_search="disabled"`)
	}
	if request.Model != "" {
		args = append(args, "--model="+request.Model)
	}
	if err := checkEffort("Codex", request.Effort, codexEfforts); err != nil {
		return Invocation{}, err
	}
	if request.Effort != "" {
		if request.Model == "" {
			return Invocation{}, errors.New("codex: select an exact model ID when specifying reasoning effort")
		}
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", request.Effort))
	}
	return Invocation{
		Args:  append(args, "-"),
		Stdin: request.Prompt,
		Decode: func(input io.Reader, output io.Writer) error {
			return decodeCodexOutput(input, output, request.OnUsage)
		},
	}, nil
}

func restrictCodexTools(ctx context.Context, binary string, request Request, invocation Invocation) (Invocation, error) {
	dir, err := filepath.Abs(request.Dir)
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve Codex workspace: %w", err)
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve Codex workspace: %w", err)
	}
	workspace, _ := json.Marshal(dir)
	projectTrust := "projects={" + string(workspace) + "={trust_level=\"untrusted\"}}"
	// Skip user config at launch and prevent project config from contributing servers.
	// An MCP table override merges by server name and cannot exclude newly added names.
	invocation.Args = append([]string{
		invocation.Args[0], "--ignore-user-config", "-c", "project_root_markers=[]", "-c", projectTrust,
	}, invocation.Args[1:]...)
	launch := []string{"-c", "project_root_markers=[]", "-c", projectTrust}
	enabled, err := codexEnabledMCPServers(ctx, binary, request.Dir, "", launch)
	if err != nil {
		return Invocation{}, err
	}
	if len(enabled) == 0 {
		return invocation, nil
	}
	servers := make([]string, 0, len(enabled))
	for _, name := range enabled {
		quoted, _ := json.Marshal(name)
		servers = append(servers, string(quoted)+"={enabled=false}")
	}
	override := "mcp_servers={" + strings.Join(servers, ",") + "}"
	remaining, err := codexEnabledMCPServers(ctx, binary, request.Dir, override, launch)
	if err != nil {
		return Invocation{}, err
	}
	if len(remaining) != 0 {
		return Invocation{}, fmt.Errorf("codex MCP restriction left enabled servers %q", remaining)
	}
	args := append([]string{invocation.Args[0], "-c", override}, invocation.Args[1:]...)
	invocation.Args = args
	return invocation, nil
}

// codexEnabledMCPServers lists the servers a session would start. launch carries the
// configuration overrides the session itself is started with, so both see the same project
// settings. --ignore-user-config is left out: the listing then also names servers from the
// user's config, which the session never loads, so the check can only over-disable.
func codexEnabledMCPServers(ctx context.Context, binary, dir, override string, launch []string) ([]string, error) {
	args := append([]string{"mcp", "list", "--json", "-c", codexOpenAIProvider}, launch...)
	args = append(args, codexToolRestrictions...)
	if override != "" {
		args = append(args, "-c", override)
	}
	cmd := process.Command(ctx, binary, args...)
	cmd.Dir = dir
	result, err := process.Output(ctx, cmd)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("codex MCP list: %w", ctx.Err())
		}
		return nil, fmt.Errorf("codex MCP list: %w", err)
	}
	var servers []struct {
		Name    *string `json:"name"`
		Enabled *bool   `json:"enabled"`
	}
	if err := json.Unmarshal(result, &servers); err != nil {
		return nil, fmt.Errorf("decode Codex MCP list: %w", err)
	}
	if servers == nil {
		return nil, errors.New("codex MCP list did not return a server list")
	}
	var enabled []string
	for _, server := range servers {
		if server.Name == nil || server.Enabled == nil {
			return nil, errors.New("codex MCP list returned an incomplete server record")
		}
		if *server.Enabled {
			enabled = append(enabled, *server.Name)
		}
	}
	return enabled, nil
}

func preflightCodex(ctx context.Context, binary string, request Request) error {
	if request.Model == "" {
		return nil
	}
	cmd := process.Command(ctx, binary, "debug", "models", "-c", codexOpenAIProvider)
	cmd.Dir = request.Dir
	result, err := process.Output(ctx, cmd)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("codex model catalog: %w", ctx.Err())
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return fmt.Errorf("codex model catalog: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return fmt.Errorf("codex model catalog: %w", err)
	}
	return checkCodexModel(bytes.NewReader(result), request)
}

func checkCodexModel(input io.Reader, request Request) error {
	var catalog struct {
		Models []struct {
			Slug   string `json:"slug"`
			Levels []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.NewDecoder(input).Decode(&catalog); err != nil {
		return fmt.Errorf("decode Codex model catalog: %w", err)
	}
	for _, model := range catalog.Models {
		if model.Slug != request.Model {
			continue
		}
		if request.Effort == "" {
			return nil
		}
		available := make([]string, 0, len(model.Levels))
		for _, level := range model.Levels {
			if level.Effort == request.Effort {
				return nil
			}
			available = append(available, level.Effort)
		}
		if len(available) == 0 {
			return fmt.Errorf("codex model %q advertises no reasoning effort settings", request.Model)
		}
		return fmt.Errorf("codex model %q does not support %q reasoning effort; available: %s", request.Model, request.Effort, strings.Join(available, ", "))
	}
	return failure.Newf("cannot use Codex model "+`"`+request.Model+`"`, "the Codex catalog has no exact model ID %q", request.Model).WithHint("codex debug models")
}

type codexEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Error   struct {
		Message string `json:"message"`
	} `json:"error"`
	Item struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Message string `json:"message"`
	} `json:"item"`
	Usage struct {
		Input  *int `json:"input_tokens"`
		Output *int `json:"output_tokens"`
	} `json:"usage"`
}

// codexTurn is what the event stream says about the latest turn.
type codexTurn struct {
	response, failure string
	completed         bool
	usage             Usage
}

func (t *codexTurn) apply(event codexEvent) error {
	switch event.Type {
	case "turn.started":
		t.response, t.completed = "", false
		t.usage = Usage{}
	case "item.completed":
		return t.applyItem(event)
	case "turn.completed":
		t.completed = true
		t.usage = Usage{InputTokens: event.Usage.Input, OutputTokens: event.Usage.Output}
	case "error":
		t.failure = event.Message
		if t.failure == "" {
			t.failure = "host reported an unspecified error"
		}
	case "turn.failed":
		if event.Error.Message != "" {
			t.failure = event.Error.Message
		} else if t.failure == "" {
			t.failure = "turn failed"
		}
	case "":
		return errors.New("missing type in Codex event")
	}
	return nil
}

func (t *codexTurn) applyItem(event codexEvent) error {
	switch event.Item.Type {
	case "agent_message":
		if t.completed {
			return errors.New("unexpected Codex agent message after turn completion")
		}
		t.response = event.Item.Text
	case "error":
		if strings.HasPrefix(event.Item.Message, "model rerouted:") {
			t.failure = event.Item.Message
		}
	}
	return nil
}

func decodeCodexOutput(input io.Reader, output io.Writer, onUsage func(Usage)) error {
	decoder := json.NewDecoder(input)
	var turn codexTurn
	for {
		var event codexEvent
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("decode Codex event: %w", err)
		}
		if err := turn.apply(event); err != nil {
			return err
		}
	}
	if turn.completed && onUsage != nil {
		onUsage(turn.usage)
	}
	if turn.failure != "" {
		return errors.New(turn.failure)
	}
	if !turn.completed {
		return errors.New("stream ended without a completed turn")
	}
	if strings.TrimSpace(turn.response) == "" {
		return errors.New("completed turn has no final agent message")
	}
	_, err := fmt.Fprintln(output, turn.response)
	return err
}

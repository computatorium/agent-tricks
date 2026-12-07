package host

import (
	"agenttricks/internal/hook"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/process"
)

//go:embed assets/claude/chat.md
var claudeChat string

const claudeRoute = "anthropic"

const claudeReviewerName = "ax-read-only-reviewer"

//go:embed assets/claude/reviewer.md
var claudeReviewer string

func claudeAdapter() adapter {
	return adapter{
		Info: Info{
			Name:           "claude",
			DisplayName:    "Claude Code",
			Provider:       "anthropic",
			SessionEnv:     []string{"CLAUDECODE"},
			Binary:         "claude",
			Description:    "Claude Code fresh sessions with workspace-scoped file tools",
			SkillCommand:   "/ax",
			Model:          true,
			Effort:         true,
			ReadOnly:       true,
			WorkspaceWrite: true,
		},
		models:    roleModels{heavy: "anthropic/opus", light: "anthropic/sonnet"},
		build:     claudeInvocation,
		preflight: preflightClaude,
		skillDir: func(home string) string {
			return filepath.Join(home, ".claude", "skills")
		},
		envSkillDir: func() string {
			if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
				return filepath.Join(dir, "skills")
			}
			return ""
		},
		extraFiles: func(skillDir string) map[string]string {
			return map[string]string{
				filepath.Join(filepath.Dir(skillDir), "agents", claudeReviewerName+".md"): claudeReviewer,
			}
		},
		skillNotes: claudeChat,
		hooks: &hookSpec{
			file:   hookFile(claudeConfigDir, "settings.json"),
			layout: matcherGroups,
			native: map[hook.Event]string{
				hook.EventSessionStart: "SessionStart", hook.EventSessionEnd: "SessionEnd", hook.EventPrompt: "UserPromptSubmit",
				hook.EventStop: "Stop", hook.EventInputNeeded: "Notification", hook.EventTool: "PostToolUse",
				hook.EventSubagentStop: "SubagentStop", hook.EventCompact: "PreCompact",
			},
			readsOutput: true, // SessionStart and UserPromptSubmit stdout is added to context (code.claude.com/docs/en/hooks)
			note:        "Claude Code settings.json (code.claude.com/docs/en/hooks, checked 2026-11-18). The user-level file is read from CLAUDE_CONFIG_DIR when set.",
		},
	}
}

func claudeInvocation(request Request) (Invocation, error) {
	if request.Provider != "" && request.Provider != claudeRoute {
		return Invocation{}, unsupportedProvider("Claude Code", request.Provider, "Anthropic")
	}
	if err := checkEffort("Claude Code", request.Effort, claudeEfforts); err != nil {
		return Invocation{}, err
	}
	if effort := os.Getenv("CLAUDE_CODE_EFFORT_LEVEL"); request.Effort != "" && effort != "" && effort != request.Effort {
		return Invocation{}, fmt.Errorf("CLAUDE_CODE_EFFORT_LEVEL=%q overrides Claude Code's requested effort %q", effort, request.Effort)
	}
	if err := checkClaudeEndpoint(request.Provider, os.Getenv("ANTHROPIC_BASE_URL")); err != nil {
		return Invocation{}, err
	}
	return Invocation{
		Args:  append(claudeArgs(request), "--output-format", "json"),
		Stdin: request.Prompt,
		Decode: func(input io.Reader, output io.Writer) error {
			return decodeClaudeResult(input, output, request)
		},
	}, nil
}

func claudeArgs(request Request) []string {
	tools := "Read,Glob,Grep"
	if !request.ReadOnly {
		tools += ",Edit,Write"
	}
	args := []string{
		"--print", "--restricted", "--safe-mode", "--strict-mcp-config",
		"--disable-slash-commands", "--no-chrome", "--no-session-persistence",
		"--permission-mode", "dontAsk", "--permission-prompts", "none", "--tools", tools,
		"--settings", `{"ultracode":false,"disableAllHooks":true,"env":{"CLAUDE_CODE_DISABLE_ULTRATHINK":"1"}}`,
	}
	if !request.ReadOnly {
		args = append(args, "--allowedTools", "Edit,Write")
	}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.Effort != "" {
		args = append(args, "--effort", request.Effort)
	}
	return args
}

func checkClaudeEndpoint(provider, endpoint string) error {
	if provider == claudeRoute && endpoint != "" && strings.TrimRight(endpoint, "/") != "https://api.anthropic.com" {
		return errors.New("cannot verify the Anthropic route with a custom ANTHROPIC_BASE_URL in Claude Code")
	}
	return nil
}

const claudeInspectRequests = `{"type":"control_request","request_id":"ax-init","request":{"subtype":"initialize"}}
{"type":"control_request","request_id":"ax-settings","request":{"subtype":"get_settings"}}
`

func preflightClaude(ctx context.Context, binary string, request Request) error {
	if request.Provider == "" && request.Model == "" && request.Effort == "" {
		return nil
	}
	args := append(claudeArgs(request), "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	cmd := process.Command(ctx, binary, args...)
	cmd.Dir, cmd.Stdin = request.Dir, strings.NewReader(claudeInspectRequests)
	result, err := process.Output(ctx, cmd)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("inspect Claude Code session settings: %w", err)
	}
	return checkClaudeSettings(bytes.NewReader(result), request)
}

type claudeControlEvent struct {
	Type     string `json:"type"`
	Response struct {
		ID      string `json:"request_id"`
		Subtype string `json:"subtype"`
		Error   string `json:"error"`
		Data    struct {
			PermissionMode string `json:"current_permission_mode"`
			Account        struct {
				Provider string `json:"apiProvider"`
			} `json:"account"`
			Effective struct {
				Env struct {
					Endpoint string `json:"ANTHROPIC_BASE_URL"`
				} `json:"env"`
			} `json:"effective"`
			Applied struct {
				Model     string `json:"model"`
				Effort    string `json:"effort"`
				Ultracode bool   `json:"ultracode"`
			} `json:"applied"`
		} `json:"response"`
	} `json:"response"`
}

func checkClaudeSettings(input io.Reader, request Request) error {
	decoder := json.NewDecoder(input)
	var initialized, configured bool
	for {
		var event claudeControlEvent
		err := decoder.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("decode Claude Code session settings: %w", err)
		}
		reply := event.Response
		if event.Type != "control_response" || (reply.ID != "ax-init" && reply.ID != "ax-settings") {
			continue
		}
		if reply.Subtype != "success" {
			return fmt.Errorf("inspect Claude Code session (%s): %s", reply.ID, reply.Error)
		}
		var problem error
		if reply.ID == "ax-init" {
			problem = checkClaudeInit(reply.Data.PermissionMode, reply.Data.Account.Provider, request)
			initialized = problem == nil
		} else {
			problem = checkClaudeApplied(reply.Data.Effective.Env.Endpoint, reply.Data.Applied.Model, reply.Data.Applied.Effort, reply.Data.Applied.Ultracode, request)
			configured = problem == nil
		}
		if problem != nil {
			return problem
		}
	}
	if !initialized || !configured {
		return errors.New("missing Claude Code session initialization or applied settings")
	}
	return nil
}

func checkClaudeInit(permissionMode, provider string, request Request) error {
	if permissionMode != "dontAsk" {
		return fmt.Errorf("unexpected Claude Code permission mode %q, expected dontAsk", permissionMode)
	}
	if request.Provider == claudeRoute && provider != "firstParty" {
		return fmt.Errorf("unexpected Claude Code provider %q, requested Anthropic", provider)
	}
	return nil
}

func checkClaudeApplied(endpoint, model, effort string, ultracode bool, request Request) error {
	if err := checkClaudeEndpoint(request.Provider, endpoint); err != nil {
		return err
	}
	if ultracode {
		return errors.New("cannot use Claude Code with Ultracode enabled because it can start additional workflows")
	}
	if model == "" || (request.Model != "" && !claudeModelMatches(request.Model, model)) {
		return fmt.Errorf("unexpected Claude Code model %q, requested %q", model, request.Model)
	}
	if request.Effort != "" && request.Effort != effort {
		return fmt.Errorf("unexpected effort %q for Claude Code model %q, requested %q", effort, model, request.Effort)
	}
	return nil
}

func claudeModelMatches(requested, actual string) bool {
	if actual == "" {
		return false
	}
	if requested == actual || requested == "default" {
		return true
	}
	requested, actual = strings.TrimSuffix(requested, "[1m]"), strings.TrimSuffix(actual, "[1m]")
	if requested == actual {
		return true
	}
	if requested == "opusplan" {
		requested = "sonnet"
	}
	switch requested {
	case "fable", "opus", "sonnet", "haiku":
		family := "claude-" + requested + "-"
		return strings.HasPrefix(actual, family) || strings.Contains(actual, "anthropic."+family)
	default:
		return false
	}
}

type claudeResult struct {
	Type       string                     `json:"type"`
	Subtype    string                     `json:"subtype"`
	IsError    *bool                      `json:"is_error"`
	Result     string                     `json:"result"`
	Errors     []string                   `json:"errors"`
	ModelUsage map[string]json.RawMessage `json:"modelUsage"`
	Usage      struct {
		Input      *int `json:"input_tokens"`
		CacheWrite *int `json:"cache_creation_input_tokens"`
		CacheRead  *int `json:"cache_read_input_tokens"`
		Output     *int `json:"output_tokens"`
	} `json:"usage"`
}

func readClaudeResult(input io.Reader) (claudeResult, error) {
	var result claudeResult
	decoder := json.NewDecoder(input)
	if err := decoder.Decode(&result); err != nil {
		return result, fmt.Errorf("decode Claude Code result: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return result, errors.New("unexpected data after Claude Code result")
	}
	if result.Type != "result" || result.Subtype == "" || result.IsError == nil {
		return result, errors.New("missing or invalid terminal result from Claude Code")
	}
	return result, nil
}

func claudeResultFailure(result claudeResult) error {
	if !*result.IsError && result.Subtype == "success" && len(result.Errors) == 0 {
		return nil
	}
	message := strings.TrimSpace(strings.Join(result.Errors, "\n"))
	if message == "" {
		message = strings.TrimSpace(result.Result)
	}
	if message == "" {
		return fmt.Errorf("unsuccessful terminal result from Claude Code (%s)", result.Subtype)
	}
	return fmt.Errorf("run Claude Code: %s", message)
}

// claudeReportedModel checks the models the run used against the requested one and returns the
// ID to report, or "" when the run used several.
func claudeReportedModel(result claudeResult, requested string) (string, error) {
	models := slices.Sorted(maps.Keys(result.ModelUsage))
	var matching []string
	for _, model := range models {
		if model != "" && (requested == "" || claudeModelMatches(requested, model)) {
			matching = append(matching, model)
		}
	}
	if requested != "" && len(matching) == 0 {
		return "", fmt.Errorf("unexpected model usage from Claude Code: reported %q, requested %q", models, requested)
	}
	if strings.TrimSpace(result.Result) == "" {
		return "", errors.New("missing final response from Claude Code")
	}
	if slices.Contains(matching, requested) {
		return requested, nil
	}
	if len(matching) != 1 {
		return "", nil
	}
	id := matching[0]
	if strings.HasSuffix(requested, "[1m]") && !strings.HasSuffix(id, "[1m]") {
		id += "[1m]"
	}
	return id, nil
}

func decodeClaudeResult(input io.Reader, output io.Writer, request Request) error {
	result, err := readClaudeResult(input)
	if err != nil {
		return err
	}
	usage := Usage{
		InputTokens:  sumClaudeInput(result.Usage.Input, result.Usage.CacheWrite, result.Usage.CacheRead),
		OutputTokens: result.Usage.Output,
	}
	if request.OnUsage != nil {
		defer func() { request.OnUsage(usage) }()
	}
	if err := claudeResultFailure(result); err != nil {
		return err
	}
	usage.ModelID, err = claudeReportedModel(result, request.Model)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, result.Result)
	return err
}

func sumClaudeInput(input *int, cache ...*int) *int {
	if input == nil || *input < 0 {
		return nil
	}
	total := *input
	for _, tokens := range cache {
		if tokens == nil {
			continue
		}
		if *tokens < 0 || *tokens > math.MaxInt-total {
			return nil
		}
		total += *tokens
	}
	return &total
}

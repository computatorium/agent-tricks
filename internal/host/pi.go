package host

import (
	"agenttricks/internal/failure"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/hook"
	"agenttricks/internal/process"
)

//go:embed assets/pi/chat.md
var piChat string

//go:embed pi_extension.ts
var piExtension string

func piAdapter() adapter {
	return adapter{
		Info: Info{
			Name:         "pi",
			DisplayName:  "pi",
			Provider:     "openai",
			SessionEnv:   []string{"PI_CODING_AGENT"},
			Binary:       "pi",
			Description:  "Fresh read-only sessions with Pi's file tools",
			SkillCommand: "/ax or /skill:ax",
			Model:        true,
			Effort:       true,
			ReadOnly:     true,
		},
		models:    roleModels{light: "openai/gpt-6-luna"},
		build:     buildPi,
		preflight: preflightPi,
		skillDir: func(home string) string {
			return filepath.Join(home, ".pi", "agent", "skills")
		},
		envSkillDir: func() string {
			if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
				return filepath.Join(dir, "skills")
			}
			return ""
		},
		extraFiles: func(skillDir string) map[string]string {
			return map[string]string{
				filepath.Join(filepath.Dir(skillDir), "extensions", "ax.ts"): piExtension,
			}
		},
		skillNotes: piChat,
		hooks: &hookSpec{
			file:      hookFile(piAgentDir, "ax-hooks.json"),
			layout:    flatEntries,
			extension: true,
			native: map[hook.Event]string{
				hook.EventSessionStart: "session_start", hook.EventSessionEnd: "session_shutdown", hook.EventPrompt: "input",
				hook.EventStop: "agent_settled", hook.EventInputNeeded: "ui_prompt_start", hook.EventTool: "tool_execution_end",
				hook.EventCompact: "session_before_compact",
			},
			note: "The Pi extension reads ax-hooks.json in the Pi agent directory (docs.pi.dev/latest/extensions, checked 2026-12-07). input-needed fires for an extension dialog. tool fires when a tool call finishes, and compact fires before session compaction. Extension commands such as /ax bypass prompt hooks. Pi's core extension API has no subagent-stop event.",
		},
	}
}

func buildPi(request Request) (Invocation, error) {
	if request.Provider != "" && request.Model == "" {
		return Invocation{}, fmt.Errorf("pi requires a model ID when a provider is selected")
	}
	if err := checkEffort("Pi", request.Effort, piEfforts); err != nil {
		return Invocation{}, err
	}
	return Invocation{
		Args:  append(piArgs(request), "--print", "--mode", "json"),
		Stdin: request.Prompt,
		Decode: func(events io.Reader, output io.Writer) error {
			return decodePiResult(events, output, request)
		},
	}, nil
}

func piArgs(request Request) []string {
	args := []string{
		"--offline", "--no-session", "--no-approve",
		"--no-extensions", "--no-mcp", "--no-skills",
		"--no-prompt-templates", "--no-themes",
		"--tools", "read,grep,find,ls",
	}
	if request.Provider != "" {
		args = append(args, "--provider", request.Provider)
	}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	if request.Effort != "" {
		args = append(args, "--thinking", request.Effort)
	}
	return args
}

func preflightPi(ctx context.Context, binary string, request Request) error {
	if request.Model == "" && request.Effort == "" {
		return nil
	}
	cmd := process.Command(ctx, binary, append(piArgs(request), "--mode", "rpc")...)
	cmd.Dir = request.Dir
	cmd.Stdin = strings.NewReader("{\"type\":\"get_state\",\"id\":\"ax-state\"}\n")
	result, err := process.Output(ctx, cmd)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			return fmt.Errorf("pi model preflight: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return fmt.Errorf("pi model preflight: %w", err)
	}
	return checkPiState(strings.NewReader(string(result)), request)
}

func checkPiState(state io.Reader, request Request) error {
	decoder := json.NewDecoder(state)
	for {
		var reply struct {
			Type    string `json:"type"`
			ID      string `json:"id"`
			Success bool   `json:"success"`
			Error   string `json:"error"`
			Data    struct {
				Model struct {
					Provider string `json:"provider"`
					ID       string `json:"id"`
				} `json:"model"`
				ThinkingLevel string `json:"thinkingLevel"`
			} `json:"data"`
		}
		err := decoder.Decode(&reply)
		if err == io.EOF {
			return fmt.Errorf("pi model preflight returned no session state")
		}
		if err != nil {
			return fmt.Errorf("decode pi session state: %w", err)
		}
		if reply.Type != "response" || reply.ID != "ax-state" {
			continue
		}
		if !reply.Success {
			return fmt.Errorf("pi model preflight failed: %s", reply.Error)
		}
		if reply.Data.Model.ID == "" {
			return fmt.Errorf("pi has no active model; check credentials and run pi --offline --list-models")
		}
		if err := checkPiModel(request, reply.Data.Model.Provider, reply.Data.Model.ID); err != nil {
			return err
		}
		if request.Effort != "" && request.Effort != reply.Data.ThinkingLevel {
			return fmt.Errorf("pi model %q selects thinking level %q; requested %q",
				reply.Data.Model.ID, reply.Data.ThinkingLevel, request.Effort)
		}
		return nil
	}
}

func checkPiModel(request Request, provider, model string) error {
	if request.Provider != "" && request.Provider != provider {
		return fmt.Errorf("pi selected provider %q; requested %q", provider, request.Provider)
	}
	if request.Model != "" && request.Model != model {
		return failure.Newf("pi ran the wrong model", "it selected %q, not the requested exact model %q", model, request.Model).WithHint("pi --offline --list-models")
	}
	return nil
}

type piMessageUsage struct {
	Input      *int `json:"input"`
	Output     *int `json:"output"`
	CacheRead  int  `json:"cacheRead"`
	CacheWrite int  `json:"cacheWrite"`
}

type piUsage struct {
	calls, input, output                      int
	unknownCalls, unknownInput, unknownOutput bool
}

func (u *piUsage) add(usage piMessageUsage, reason, responseID string) {
	input := usage.CacheRead + usage.CacheWrite
	if usage.Input != nil {
		input += *usage.Input
	}
	var output int
	if usage.Output != nil {
		output = *usage.Output
	}
	switch reason {
	case "stop", "length", "toolUse", "deferred":
	default:
		if responseID == "" && input == 0 && output == 0 {
			u.unknownCalls, u.unknownInput, u.unknownOutput = true, true, true
			return
		}
	}
	u.calls++
	u.input += input
	u.output += output
	u.unknownInput = u.unknownInput || usage.Input == nil
	u.unknownOutput = u.unknownOutput || usage.Output == nil
}

func (u piUsage) result() Usage {
	var usage Usage
	if u.calls == 0 {
		return usage
	}
	if !u.unknownCalls {
		usage.ModelCalls = &u.calls
	}
	if !u.unknownInput {
		usage.InputTokens = &u.input
	}
	if !u.unknownOutput {
		usage.OutputTokens = &u.output
	}
	return usage
}

type piMessage struct {
	Role                  string          `json:"role"`
	Provider              string          `json:"provider"`
	Model                 string          `json:"model"`
	ProviderThinkingLevel string          `json:"providerThinkingLevel"`
	ThinkingLevel         string          `json:"thinkingLevel"`
	StopReason            string          `json:"stopReason"`
	ErrorMessage          string          `json:"errorMessage"`
	ResponseID            string          `json:"responseId"`
	Content               json.RawMessage `json:"content"`
	Usage                 piMessageUsage  `json:"usage"`
}

// piRun is what the event stream says about one run.
type piRun struct {
	last           *piMessage
	ended, aborted bool
	usage          piUsage
}

func scanPiEvents(events io.Reader) (piRun, error) {
	decoder := json.NewDecoder(events)
	var run piRun
	for {
		var event struct {
			Type      string     `json:"type"`
			Message   *piMessage `json:"message"`
			WillRetry bool       `json:"willRetry"`
			Aborted   bool       `json:"aborted"`
		}
		err := decoder.Decode(&event)
		if err == io.EOF {
			return run, nil
		}
		if err != nil {
			return run, fmt.Errorf("decode pi event: %w", err)
		}
		switch event.Type {
		case "agent_start":
			run.ended, run.aborted = false, false
			run.last = nil
		case "message_end":
			if event.Message != nil && event.Message.Role == "assistant" {
				run.last = event.Message
				run.usage.add(run.last.Usage, run.last.StopReason, run.last.ResponseID)
			}
		case "agent_end":
			run.ended = !event.WillRetry
		case "agent_settled":
			run.aborted = event.Aborted
		}
	}
}

// checkPiFinish rejects a run that did not end in a completed answer.
func checkPiFinish(run piRun) error {
	if run.aborted {
		return fmt.Errorf("pi response was aborted")
	}
	last := run.last
	if last == nil {
		return fmt.Errorf("pi produced no assistant response")
	}
	if last.StopReason != "stop" {
		if last.ErrorMessage != "" {
			return fmt.Errorf("pi response ended with %s: %s", last.StopReason, last.ErrorMessage)
		}
		return fmt.Errorf("pi response ended with %q", last.StopReason)
	}
	if !run.ended {
		return fmt.Errorf("pi response stream ended before the run completed")
	}
	return nil
}

// piEffort returns the effort the response reports and checks it against the
// requested one.
func piEffort(last *piMessage, request Request) (string, error) {
	effort := last.ProviderThinkingLevel
	if effort == "" {
		effort = last.ThinkingLevel
	}
	if request.Effort != "" {
		for _, level := range []string{last.ThinkingLevel, last.ProviderThinkingLevel} {
			if level != "" && level != request.Effort && (level == last.ThinkingLevel || slices.Contains(piEfforts, level)) {
				return "", fmt.Errorf("pi response reported thinking level %q; requested %q", level, request.Effort)
			}
		}
	}
	return effort, nil
}

func piText(content json.RawMessage) (string, error) {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return "", fmt.Errorf("decode pi response content: %w", err)
	}
	var text strings.Builder
	for _, block := range blocks {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return "", fmt.Errorf("pi completed without a final text response")
	}
	return text.String(), nil
}

func decodePiResult(events io.Reader, output io.Writer, request Request) error {
	run, err := scanPiEvents(events)
	if err != nil {
		return err
	}
	report := run.usage.result()
	if request.OnUsage != nil {
		defer func() { request.OnUsage(report) }()
	}
	if err := checkPiFinish(run); err != nil {
		return err
	}
	last := run.last
	if err := checkPiModel(request, last.Provider, last.Model); err != nil {
		return err
	}
	effort, err := piEffort(last, request)
	if err != nil {
		return err
	}
	text, err := piText(last.Content)
	if err != nil {
		return err
	}
	report.ModelID = last.Model
	report.Effort = effort
	_, err = fmt.Fprintln(output, text)
	return err
}

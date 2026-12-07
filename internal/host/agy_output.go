package host

import (
	"agenttricks/internal/failure"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"agenttricks/internal/process"
)

func preflightAGY(ctx context.Context, binary string, request Request) error {
	settings, err := agySessionSettings(false)
	if err != nil {
		return err
	}
	hooks, err := agyInspect(ctx, binary, request, settings, "/hooks")
	if err != nil {
		return err
	}
	if err := checkAGYHooks(hooks); err != nil {
		return err
	}
	if request.Model == "" && request.Effort == "" {
		return nil
	}
	model, err := agyInspect(ctx, binary, request, settings, "/model")
	if err != nil {
		return err
	}
	return checkAGYSelection(model, request)
}

func agyInspect(ctx context.Context, binary string, request Request, settings agySettings, command string) ([]byte, error) {
	args := append(agyArgs(request, settings), "--output-format", "json", "--print", command)
	cmd := process.Command(ctx, binary, args...)
	cmd.Dir = request.Dir
	result, err := process.Output(ctx, cmd)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("agy %s preflight: %w", command, ctx.Err())
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("agy %s preflight: %s", command, strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("agy %s preflight: %w", command, err)
	}
	return result, nil
}

func decodeAGYCommand(data []byte, command string, result any) error {
	var reply struct {
		Status  string `json:"status"`
		Error   string `json:"error"`
		Command struct {
			Name string          `json:"name"`
			Data json.RawMessage `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return fmt.Errorf("decode Antigravity %s reply: %w", command, err)
	}
	if reply.Status != "SUCCESS" || reply.Error != "" {
		return fmt.Errorf("agy /%s preflight status %q: %s", command, reply.Status, reply.Error)
	}
	if reply.Command.Name != command {
		return fmt.Errorf("agy /%s did not return command metadata", command)
	}
	if err := json.Unmarshal(reply.Command.Data, result); err != nil {
		return fmt.Errorf("decode Antigravity %s data: %w", command, err)
	}
	return nil
}

func checkAGYHooks(data []byte) error {
	var active struct {
		Hooks []struct {
			Name    string `json:"name"`
			Enabled *bool  `json:"enabled"`
		} `json:"hooks"`
	}
	if err := decodeAGYCommand(data, "hooks", &active); err != nil {
		return err
	}
	if active.Hooks == nil {
		return errors.New("agy /hooks did not report the configured hooks")
	}
	for _, hook := range active.Hooks {
		if hook.Enabled == nil || *hook.Enabled {
			return failure.New(fmt.Sprintf("cannot run agy with hook %q", hook.Name), "it may run outside the model's tool permissions").
				WithHint("use a workspace and AGY configuration with hooks disabled")
		}
	}
	return nil
}

func checkAGYSelection(data []byte, request Request) error {
	var selection struct {
		ID     string `json:"id"`
		Effort string `json:"effort"`
	}
	if err := decodeAGYCommand(data, "model", &selection); err != nil {
		return err
	}
	if selection.ID == "" {
		return errors.New("agy /model did not report the selected model")
	}
	if request.Model != "" && request.Model != selection.ID {
		return fmt.Errorf("agy selected model %q; requested exact model %q", selection.ID, request.Model)
	}
	if request.Effort != "" && request.Effort != selection.Effort {
		return fmt.Errorf("agy selected effort %q; requested %q", selection.Effort, request.Effort)
	}
	return nil
}

type agyEvent struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	Init           struct {
		Model          string `json:"model"`
		PermissionMode string `json:"permission_mode"`
	} `json:"init"`
	Result struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Error          string `json:"error"`
		Response       string `json:"response"`
		NumTurns       int    `json:"num_turns"`
		Usage          struct {
			InputTokens  *int `json:"input_tokens"`
			OutputTokens *int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"result"`
}

// agyRun is what the event stream says about one conversation.
type agyRun struct {
	conversation, response string
	usage                  Usage
	completed              bool
}

func (r *agyRun) applyInit(event agyEvent, request Request, permissionMode string) error {
	if r.conversation != "" || event.ConversationID == "" {
		return errors.New("agy reported an invalid session initialization")
	}
	r.conversation = event.ConversationID
	if request.Model != "" && request.Model != event.Init.Model {
		return fmt.Errorf("agy ran model %q; requested exact model %q", event.Init.Model, request.Model)
	}
	if permissionMode != event.Init.PermissionMode {
		return fmt.Errorf("agy ran tool permission mode %q; required %q", event.Init.PermissionMode, permissionMode)
	}
	r.usage.ModelID = event.Init.Model
	return nil
}

func (r *agyRun) applyResult(event agyEvent) error {
	result := event.Result
	if result.Status != "SUCCESS" || result.Error != "" {
		return fmt.Errorf("agy result status %q: %s", result.Status, result.Error)
	}
	if r.conversation == "" || r.conversation != result.ConversationID || result.NumTurns != 1 {
		return errors.New("agy result did not complete one fresh turn in the initialized conversation")
	}
	r.response = result.Response
	r.usage.InputTokens = result.Usage.InputTokens
	r.usage.OutputTokens = result.Usage.OutputTokens
	r.completed = true
	return nil
}

func (r *agyRun) apply(event agyEvent, request Request, permissionMode string) error {
	if r.completed {
		return errors.New("agy reported an event after its final result")
	}
	switch event.Event {
	case "init":
		return r.applyInit(event, request, permissionMode)
	case "result":
		return r.applyResult(event)
	case "":
		return errors.New("missing type in Antigravity event")
	}
	return nil
}

func decodeAGYOutput(input io.Reader, output io.Writer, request Request, permissionMode string) error {
	decoder := json.NewDecoder(input)
	var run agyRun
	for {
		var event agyEvent
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("decode Antigravity event: %w", err)
		}
		if err := run.apply(event, request, permissionMode); err != nil {
			return err
		}
	}
	response := run.response
	if !run.completed || strings.TrimSpace(response) == "" {
		return errors.New("agy stream ended without a completed response")
	}
	if !strings.HasSuffix(response, "\n") {
		response += "\n"
	}
	if request.OnUsage != nil {
		request.OnUsage(run.usage)
	}
	_, err := io.WriteString(output, response)
	return err
}

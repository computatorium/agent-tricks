package host

import (
	"agenttricks/internal/failure"
	"agenttricks/internal/hook"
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

//go:embed assets/cursor/chat.md
var cursorChat string

//go:embed assets/cursor/reviewer.md
var cursorReviewer string

func cursorAdapter() adapter {
	return adapter{
		Info: Info{
			Name:           "cursor",
			DisplayName:    "Cursor",
			Provider:       "cursor",
			SessionEnv:     []string{"CURSOR_AGENT"},
			NativeModelIDs: true,
			Binary:         "agent",
			Description:    "Cursor Agent fresh read-only sessions in Ask mode",
			SkillCommand:   "/ax",
			Model:          true,
			ReadOnly:       true,
		},
		locate:   locateCursorCLI,
		desktop:  locateCursorDesktop,
		models:   roleModels{fixedEffort: true},
		build:    cursorInvocation,
		restrict: restrictCursor,
		skillDir: func(home string) string {
			return filepath.Join(home, ".cursor", "skills")
		},
		envSkillDir: func() string {
			if dir := strings.TrimSpace(os.Getenv("CURSOR_CONFIG_DIR")); filepath.IsAbs(dir) {
				return filepath.Join(dir, "skills")
			}
			return ""
		},
		extraFiles: func(skillDir string) map[string]string {
			return map[string]string{
				filepath.Join(filepath.Dir(skillDir), "agents", "ax-read-only-reviewer.md"): cursorReviewer,
			}
		},
		skillNotes:  cursorChat,
		commandArgs: cursorCommandArgs,
		hooks: &hookSpec{
			file:   hookFile(cursorHookDir, "hooks.json"),
			layout: flatEntries,
			native: map[hook.Event]string{
				hook.EventSessionStart: "sessionStart", hook.EventSessionEnd: "sessionEnd", hook.EventPrompt: "beforeSubmitPrompt",
				hook.EventStop: "stop", hook.EventTool: "postToolUse", hook.EventSubagentStop: "subagentStop",
				hook.EventCompact: "preCompact",
			},
			note: "Cursor ~/.cursor/hooks.json (cursor.com/docs/hooks, checked 2026-11-18). Cursor has no event for permission or input needed, so input-needed is unavailable.",
		},
	}
}

func cursorInvocation(request Request) (Invocation, error) {
	if request.Provider != "" && request.Provider != "cursor" {
		return Invocation{}, unsupportedProvider("Cursor Agent", request.Provider, "Cursor")
	}
	if endpoint := os.Getenv("CURSOR_API_ENDPOINT"); request.Provider == "cursor" && endpoint != "" && strings.TrimRight(endpoint, "/") != "https://api2.cursor.sh" {
		return Invocation{}, errors.New("cannot verify the Cursor route with a custom CURSOR_API_ENDPOINT in Cursor Agent")
	}
	if strings.ContainsRune(request.Prompt, 0) {
		return Invocation{}, errors.New("unexpected NUL byte in Cursor Agent prompt")
	}
	args := []string{"--print", "--mode", "ask", "--sandbox", "enabled", "--output-format", "stream-json"}
	if request.Model != "" {
		args = append(args, "--model", request.Model)
	}
	prompt := request.Prompt
	if trimmed := strings.TrimSpace(prompt); strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "&") {
		prompt = "Task\n\n" + prompt
	}
	return Invocation{Args: args, Stdin: prompt, Decode: cursorDecoder(request, "")}, nil
}

func restrictCursor(ctx context.Context, binary string, request Request, invocation Invocation) (Invocation, error) {
	configDir := cursorConfigDir()
	if configDir != "" && !filepath.IsAbs(configDir) {
		configDir = filepath.Join(request.Dir, configDir)
	}
	settings, err := cursorReadOnlyConfig(configDir)
	if err != nil {
		return Invocation{}, err
	}
	tempRoot, err := filepath.Abs(os.TempDir())
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve Cursor session configuration directory: %w", err)
	}
	dir, err := os.MkdirTemp(tempRoot, "ax-cursor-config-")
	if err != nil {
		return Invocation{}, fmt.Errorf("create Cursor session configuration: %w", err)
	}
	invocation.Cleanup = func() { _ = os.RemoveAll(dir) }
	if err := os.WriteFile(filepath.Join(dir, "cli-config.json"), settings, 0600); err != nil {
		return invocation, fmt.Errorf("write Cursor session configuration: %w", err)
	}
	// The overlay replaces the whole configuration directory, which would hide the sign-in.
	linkCursorAuth(configDir, dir)
	invocation.Env = append(invocation.Env, "CURSOR_CONFIG_DIR="+dir)
	if request.Model == "" {
		return invocation, nil
	}
	label, err := cursorModelInventory(ctx, binary, request, invocation.Env)
	if err == nil {
		invocation.Decode = cursorDecoder(request, label)
	}
	return invocation, err
}

func cursorConfigDir() string {
	if dir := strings.TrimSpace(os.Getenv("CURSOR_CONFIG_DIR")); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); dir != "" {
		return filepath.Join(dir, "cursor")
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cursor")
}

func cursorReadOnlyConfig(dir string) ([]byte, error) {
	config := map[string]json.RawMessage{
		"version": json.RawMessage(`1`),
		"editor":  json.RawMessage(`{"vimMode":false}`),
	}
	if dir != "" {
		data, err := readCursorConfig(filepath.Join(dir, "cli-config.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read Cursor CLI configuration: %w", err)
		}
		if err == nil {
			if err := json.Unmarshal(data, &config); err != nil || config == nil {
				return nil, errors.New("expected a JSON object for Cursor CLI configuration")
			}
		}
	}
	permissions := map[string]json.RawMessage{"allow": json.RawMessage(`[]`)}
	if raw := config["permissions"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &permissions); err != nil || permissions == nil {
			return nil, errors.New("expected a JSON object for Cursor CLI permissions")
		}
	}
	var deny []string
	if raw := permissions["deny"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &deny); err != nil {
			return nil, errors.New("expected strings in Cursor CLI permission denials")
		}
	}
	denials, err := json.Marshal(append(deny, "Write(**)", "Shell(*)", "Mcp(*:*)", "WebFetch(*)"))
	if err != nil {
		return nil, err
	}
	permissions["deny"] = denials
	config["permissions"], err = json.Marshal(permissions)
	if err != nil {
		return nil, err
	}
	if mode := string(config["approvalMode"]); mode == "" || mode == `"unrestricted"` {
		config["approvalMode"] = json.RawMessage(`"allowlist"`)
	}
	return json.Marshal(config)
}

func readCursorConfig(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	file, err := openCursorConfig(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("file changed while opening")
	}
	return io.ReadAll(file)
}

func cursorModelInventory(ctx context.Context, binary string, request Request, env []string) (string, error) {
	cmd := process.Command(ctx, binary, cursorCommandArgs(binary, []string{"models"})...)
	cmd.Dir = request.Dir
	cmd.Env = append(cmd.Environ(), env...)
	cmd.Env = append(cmd.Env, "NO_COLOR=1", "FORCE_COLOR=0")
	result, err := process.Output(ctx, cmd)
	if err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("list Cursor models: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		if message := strings.TrimSpace(string(result)); message != "" {
			return "", fmt.Errorf("list Cursor models: %s", message)
		}
		return "", fmt.Errorf("list Cursor models: %w", err)
	}
	return cursorModelLabel(string(result), request.Model)
}

func cursorModelLabel(inventory, model string) (string, error) {
	var listing bool
	for line := range strings.SplitSeq(inventory, "\n") {
		line = strings.TrimSpace(line)
		if line == "Available models" {
			listing = true
			continue
		}
		if !listing {
			continue
		}
		if strings.HasPrefix(line, "Tip:") {
			break
		}
		for _, marker := range []string{" (current, default)", " (current)", " (default)"} {
			line = strings.TrimSuffix(line, marker)
		}
		id, label, _ := strings.Cut(line, " - ")
		if id == model {
			if label == "" {
				return id, nil
			}
			return label, nil
		}
	}
	return "", failure.Newf("cannot use Cursor model "+`"`+model+`"`, "the Cursor model list has no exact model ID %q", model).WithHint("agent models")
}

func cursorDecoder(request Request, modelLabel string) func(io.Reader, io.Writer) error {
	return func(input io.Reader, output io.Writer) error {
		return decodeCursorResult(input, output, request, modelLabel)
	}
}

type cursorEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Model     string `json:"model"`
	IsError   *bool  `json:"is_error"`
	Result    string `json:"result"`
}

// cursorRun is what the event stream says about one session.
type cursorRun struct {
	session, model, answer string
	completed              bool
}

func (r *cursorRun) apply(event cursorEvent) error {
	if r.completed {
		return errors.New("unexpected Cursor Agent event after its terminal result")
	}
	switch event.Type {
	case "":
		return errors.New("missing type in Cursor Agent event")
	case "system":
		if event.Subtype == "init" {
			if r.session != "" || event.SessionID == "" {
				return errors.New("invalid or duplicate session initialization from Cursor Agent")
			}
			r.session, r.model = event.SessionID, event.Model
		}
	case "user", "assistant", "tool_call":
		if r.session == "" || r.session != event.SessionID {
			return errors.New("no matching initialized session for Cursor Agent event")
		}
	case "result":
		if event.Subtype != "success" || event.IsError == nil || *event.IsError {
			if message := strings.TrimSpace(event.Result); message != "" {
				return fmt.Errorf("run Cursor Agent: %s", message)
			}
			return fmt.Errorf("unsuccessful terminal result from Cursor Agent (%s)", event.Subtype)
		}
		if r.session == "" || r.session != event.SessionID {
			return errors.New("no matching initialized session for Cursor Agent result")
		}
		r.answer, r.completed = event.Result, true
	}
	return nil
}

func decodeCursorResult(input io.Reader, output io.Writer, request Request, modelLabel string) error {
	decoder := json.NewDecoder(input)
	var run cursorRun
	for {
		var event cursorEvent
		if err := decoder.Decode(&event); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("decode Cursor Agent event: %w", err)
		}
		if err := run.apply(event); err != nil {
			return err
		}
	}
	if !run.completed {
		return errors.New("end of Cursor Agent stream without a terminal result")
	}
	if modelLabel != "" && run.model != modelLabel && run.model != request.Model {
		return fmt.Errorf("unexpected model from Cursor Agent: reported %q, requested %q (%s)", run.model, request.Model, modelLabel)
	}
	if strings.TrimSpace(run.answer) == "" {
		return errors.New("missing final response from Cursor Agent")
	}
	if request.OnUsage != nil {
		var usage Usage
		if modelLabel != "" && request.Model != "auto" {
			usage.ModelID = request.Model
		}
		request.OnUsage(usage)
	}
	_, err := fmt.Fprintln(output, run.answer)
	return err
}

// linkCursorAuth makes the user's sign-in file visible in the session overlay without copying
// credentials into the temporary directory. Best effort: without it the session reports that
// Cursor Agent is signed out.
func linkCursorAuth(from, to string) {
	if from == "" {
		return
	}
	source := filepath.Join(from, "auth.json")
	if info, err := os.Stat(source); err == nil && info.Mode().IsRegular() {
		_ = os.Symlink(source, filepath.Join(to, "auth.json"))
	}
}

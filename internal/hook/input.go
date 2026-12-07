package hook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

// MaxInput caps how much of a harness's JSON is read; a hook never needs more.
const MaxInput = 1 << 20

// Input is the part of a harness's hook JSON that ax uses. Harnesses name the
// same facts differently. inputKeys lists the accepted names for each field.
type Input struct {
	Session string
	Prompt  string
	Message string // what the harness says it is waiting for
	Model   string
	Tool    string
	Dir     string
	Kind    string // what kind of notification an input-needed event is, where the harness says
}

var inputKeys = map[string][]string{
	"session": {"session_id", "conversation_id", "sessionId", "sessionID", "thread_id"},
	"prompt":  {"prompt", "user_prompt", "text"},
	"message": {"message", "last_assistant_message", "reason"},
	"model":   {"model", "model_id"},
	"tool":    {"tool_name", "toolName", "tool"},
	"dir":     {"cwd", "directory"},
	"kind":    {"notification_type"},
}

// ReadInput reads and decodes the JSON on r. It gives up when ctx ends, so a
// harness that never closes the pipe cannot stall the hook. A JSON null yields
// an empty Input. Other non-object values and malformed JSON return an error.
func ReadInput(ctx context.Context, r io.Reader) (Input, error) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(r, MaxInput))
		done <- result{data, err}
	}()
	select {
	case <-ctx.Done():
		return Input{}, ctx.Err()
	case res := <-done:
		if res.err != nil {
			return Input{}, res.err
		}
		return parseInput(res.data)
	}
}

func parseInput(data []byte) (Input, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return Input{}, errors.New("hook input is not a JSON object")
	}
	pick := func(name string) string {
		for _, key := range inputKeys[name] {
			var text string
			if json.Unmarshal(fields[key], &text) == nil && text != "" {
				return text
			}
		}
		return ""
	}
	return Input{
		Session: pick("session"), Prompt: pick("prompt"), Message: pick("message"),
		Model: pick("model"), Tool: pick("tool"), Dir: pick("dir"), Kind: pick("kind"),
	}, nil
}

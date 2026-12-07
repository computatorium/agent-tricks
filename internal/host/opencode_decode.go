package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

type openCodeEvent struct {
	Type    string `json:"type"`
	Session string `json:"sessionID"`
	Error   struct {
		Message string `json:"message"`
	} `json:"error"`
	Part struct {
		Message string `json:"messageID"`
		Text    string `json:"text"`
		Reason  string `json:"reason"`
		Tool    string `json:"tool"`
	} `json:"part"`
}

// openCodeStream is what the event stream says about one session.
type openCodeStream struct {
	session, finalID, reason string
	messages                 map[string]*strings.Builder
}

func (s *openCodeStream) apply(event openCodeEvent) error {
	if event.Type == "error" {
		return fmt.Errorf("OpenCode run failed: %s", event.Error.Message)
	}
	if !strings.HasPrefix(event.Session, "ses_") || s.session != "" && event.Session != s.session {
		return errors.New("OpenCode stream has no consistent session ID")
	}
	s.session = event.Session
	switch event.Type {
	case "text":
		text := s.messages[event.Part.Message]
		if text == nil {
			text = new(strings.Builder)
			s.messages[event.Part.Message] = text
		}
		text.WriteString(event.Part.Text)
	case "step_finish":
		s.finalID, s.reason = event.Part.Message, event.Part.Reason
	case "tool_use":
		if !slices.Contains(opencodeReadActions, event.Part.Tool) {
			return fmt.Errorf("OpenCode attempted a tool outside the ax read-only profile: %s", event.Part.Tool)
		}
	}
	return nil
}

func readOpenCodeStream(input io.Reader) (*openCodeStream, error) {
	decoder := json.NewDecoder(input)
	stream := &openCodeStream{messages: make(map[string]*strings.Builder)}
	for {
		var event openCodeEvent
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			return stream, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode OpenCode event: %w", err)
		}
		if err := stream.apply(event); err != nil {
			return nil, err
		}
	}
}

func decodeOpenCode(input io.Reader, output io.Writer, req Request, export func(string) ([]byte, error)) error {
	stream, err := readOpenCodeStream(input)
	if err != nil {
		return err
	}
	final := stream.messages[stream.finalID]
	if stream.finalID == "" || stream.reason != "stop" || final == nil || strings.TrimSpace(final.String()) == "" {
		return fmt.Errorf("OpenCode has no completed final response (finish reason %q)", stream.reason)
	}
	data, err := export(stream.session)
	if err != nil {
		return err
	}
	receipt, err := checkOpenCodeExport(data, req, stream.session, stream.finalID)
	if err != nil {
		return err
	}
	if req.OnUsage != nil {
		req.OnUsage(receipt)
	}
	response := final.String()
	if !strings.HasSuffix(response, "\n") {
		response += "\n"
	}
	_, err = io.WriteString(output, response)
	return err
}

type openCodeExport struct {
	Info struct {
		ID      string `json:"id"`
		Outcome string `json:"outcome"`
		Tokens  *struct {
			Input     int `json:"input"`
			Output    int `json:"output"`
			Reasoning int `json:"reasoning"`
			Cache     struct {
				Read  int `json:"read"`
				Write int `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
	} `json:"info"`
	Messages []struct {
		ID      string        `json:"id"`
		Type    string        `json:"type"`
		Agent   string        `json:"agent"`
		Model   opencodeModel `json:"model"`
		Finish  string        `json:"finish"`
		Outcome string        `json:"outcome"`
	} `json:"messages"`
}

// finalModel walks the exported messages, rejects any assistant turn that ran something other than
// requested, and returns the model of the final turn.
func (e openCodeExport) finalModel(requested opencodeModel, finalID string) (final opencodeModel, err error) {
	var turns, succeeded int
	for _, message := range e.Messages {
		switch message.Type {
		case "user":
			turns++
		case "idle":
			if message.Outcome == "succeeded" {
				succeeded++
			}
		case "assistant":
			model := message.Model
			if message.Agent != "build" || model.Provider == "" || model.ID == "" ||
				requested.ID != "" && (model.ID != requested.ID || model.Provider != requested.Provider) ||
				requested.Variant != "" && model.Variant != requested.Variant {
				return final, fmt.Errorf("OpenCode ran %s/%s#%s with agent %q; requested %s/%s#%s", model.Provider, model.ID, model.Variant, message.Agent, requested.Provider, requested.ID, requested.Variant)
			}
			if message.ID == finalID && message.Finish == "stop" {
				final = model
			}
		}
	}
	if turns != 1 || succeeded != 1 || final.ID == "" {
		return final, errors.New("OpenCode session export did not confirm one fresh completed turn")
	}
	return final, nil
}

func checkOpenCodeExport(data []byte, req Request, session, finalID string) (Usage, error) {
	var result openCodeExport
	if err := json.Unmarshal(data, &result); err != nil {
		return Usage{}, fmt.Errorf("decode OpenCode session export: %w", err)
	}
	if result.Info.ID != session || result.Info.Outcome != "succeeded" {
		return Usage{}, errors.New("OpenCode session export did not confirm success")
	}
	requested, err := opencodeSelection(req)
	if err != nil {
		return Usage{}, err
	}
	final, err := result.finalModel(requested, finalID)
	if err != nil {
		return Usage{}, err
	}
	receipt := Usage{ModelID: final.ID, Effort: final.Variant}
	if final.Variant != "" && strings.Contains(req.Model, "#") {
		receipt.ModelID += "#" + final.Variant
	}
	if t := result.Info.Tokens; t != nil {
		input, output := t.Input+t.Cache.Read+t.Cache.Write, t.Output+t.Reasoning
		receipt.InputTokens, receipt.OutputTokens = &input, &output
	}
	return receipt, nil
}

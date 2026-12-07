package logs

import (
	"bytes"
	"strings"

	"agenttricks/internal/usage"
)

// VS Code keeps a Copilot chat session as a log of edits to one JSON
// document: kind 0 is the whole document, kind 2 appends to a list and kind 1
// sets a value at the path k. The request list and each request's result
// arrive in separate lines, so the request's time and model wait in the state.
func parseCopilot(line []byte, st *parseState, out *[]record) {
	switch {
	case bytes.HasPrefix(line, []byte(`{"kind":2,"k":["requests"]`)):
		if o := decode(line); o != nil {
			// A splice index below the end replaces the requests from there on.
			if index, ok := o["i"].(float64); ok && index >= 0 && index < float64(len(st.Requests)) {
				st.Requests = st.Requests[:int(index)]
			}
			st.Requests = append(st.Requests, copilotRequests(o["v"])...)
		}
	case bytes.HasPrefix(line, []byte(`{"kind":1,"k":["requests",`)) && has(line, `"result"]`, `"promptTokens"`):
		o := decode(line)
		path, _ := o["k"].([]any)
		if len(path) != 3 || path[2] != "result" {
			return
		}
		index, ok := path[1].(float64)
		if !ok {
			return
		}
		copilotResult(st, int(index), object(o, "v"), out)
	case bytes.HasPrefix(line, []byte(`{"kind":0,`)):
		if o := decode(line); o != nil {
			copilotSnapshot(st, object(o, "v"), out)
		}
	}
}

func copilotRequests(v any) []copilotRequest {
	list, _ := v.([]any)
	var requests []copilotRequest
	for _, item := range list {
		m, _ := item.(map[string]any)
		requests = append(requests, copilotRequest{ID: text(m, "requestId"), Time: millis(m["timestamp"]), Model: text(m, "modelId")})
	}
	return requests
}

// copilotSnapshot reads a whole-document line, which VS Code writes first and
// again when it compacts a long session.
func copilotSnapshot(st *parseState, doc map[string]any, out *[]record) {
	if id := text(doc, "sessionId"); id != "" {
		st.Session = id
	}
	list, _ := doc["requests"].([]any)
	st.Requests = copilotRequests(list)
	for i, item := range list {
		m, _ := item.(map[string]any)
		if result := object(m, "result"); result != nil {
			copilotResult(st, i, result, out)
		}
	}
}

func copilotResult(st *parseState, index int, result map[string]any, out *[]record) {
	u := object(result, "usage")
	if u == nil || index < 0 || index >= len(st.Requests) {
		return
	}
	request := st.Requests[index]
	model := firstTruthy(text(object(result, "metadata"), "resolvedModel"), request.Model)
	name, _ := model.(string)
	r := record{
		Surface: string(usage.SurfaceIDE), Input: count(u, "promptTokens"), Output: count(u, "completionTokens"),
		UID: request.ID, Session: st.Session,
	}
	emit(out, r, float64(request.Time), strings.TrimPrefix(name, "copilot/"), "")
}

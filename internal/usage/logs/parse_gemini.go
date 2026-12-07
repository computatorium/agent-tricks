package logs

import "agenttricks/internal/usage"

// parseGemini parses a whole Gemini CLI chat file, which is one JSON document.
func parseGemini(data []byte, st *parseState, out *[]record) {
	doc := decode(data)
	messages, _ := doc["messages"].([]any)
	session := text(doc, "sessionId")
	for _, item := range messages {
		m, _ := item.(map[string]any)
		t := object(m, "tokens")
		if t == nil {
			continue
		}
		cached, thoughts := count(t, "cached"), count(t, "thoughts")
		model := firstTruthy(m["model"], "gemini")
		r := record{
			Surface: string(usage.SurfaceCLI), Input: max(count(t, "input")-cached, 0),
			Output: count(t, "output") + thoughts, CacheRead: cached, Reasoning: thoughts,
			UID: text(m, "id"), Session: session,
		}
		emit(out, r, m["timestamp"], model, "google")
	}
}

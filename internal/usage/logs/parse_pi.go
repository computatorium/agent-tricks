package logs

import (
	"bytes"
	"math"

	"agenttricks/internal/usage"
)

// truthy mirrors the "first usable value" rule of the log formats: absent,
// null, zero and empty values are skipped.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case float64:
		return x != 0
	case bool:
		return x
	}
	return true
}

func firstTruthy(values ...any) any {
	for _, v := range values {
		if truthy(v) {
			return v
		}
	}
	return nil
}

func parsePi(line []byte, st *parseState, out *[]record) {
	if st.Session == "" && bytes.HasPrefix(line, []byte(`{"type":"session"`)) {
		if header := decode(line); header != nil && text(header, "type") == "session" {
			st.Session, st.Project = text(header, "id"), text(header, "cwd")
		}
		return
	}
	if !has(line, `"usage"`) {
		return
	}
	o := decode(line)
	if o == nil {
		return
	}
	src, when := piSource(o)
	if src == nil {
		return
	}
	u := object(src, "usage")
	var cost float64
	var hasCost bool
	if c, ok := u["cost"].(map[string]any); ok {
		cost, hasCost = number(c, "total")
	} else {
		cost, hasCost = number(u, "cost")
	}
	hour := count(u, "cacheWrite1h")
	write, hour := splitCacheWrite(count(u, "cacheWrite"), hour)
	output := count(u, "output")
	r := record{
		Surface: string(usage.SurfaceCLI), Input: count(u, "input"), Output: output,
		CacheRead: count(u, "cacheRead"), CacheWrite: write, CacheHour: hour,
		Reasoning: min(count(u, "reasoning"), output), Cost: cost, HasCost: hasCost && cost >= 0 && !math.IsNaN(cost),
		Session: st.Session, Project: st.Project,
	}
	r.UID, _ = src["responseId"].(string)
	emit(out, r, when, src["model"], src["provider"])
}

// piSource finds the object holding model and usage: an assistant message, or
// a bare usage entry.
func piSource(o map[string]any) (src map[string]any, when any) {
	if m := object(o, "message"); m != nil && object(m, "usage") != nil {
		if text(m, "role") != "assistant" {
			return nil, nil
		}
		return m, firstTruthy(m["timestamp"], o["timestamp"], o["ts"])
	}
	if text(o, "type") == "usage" && object(o, "usage") != nil {
		return o, firstTruthy(o["timestamp"], o["ts"])
	}
	return nil, nil
}

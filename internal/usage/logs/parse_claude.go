package logs

import (
	"strings"

	"agenttricks/internal/usage"
)

// claudeSurface maps the entrypoint Claude Code logs to a surface.
func claudeSurface(entrypoint string) string {
	entry := strings.ToLower(entrypoint)
	switch {
	case strings.Contains(entry, "desktop"):
		return string(usage.SurfaceDesktop)
	case strings.Contains(entry, "vscode"), strings.Contains(entry, "ide"):
		return string(usage.SurfaceIDE)
	case strings.Contains(entry, "sdk"):
		return string(usage.SurfaceSDK)
	}
	return string(usage.SurfaceCLI)
}

func parseClaude(line []byte, st *parseState, out *[]record) {
	if !has(line, `"usage"`, `"assistant"`) {
		return
	}
	o := decode(line)
	m := object(o, "message")
	if o == nil || text(o, "type") != "assistant" || m == nil {
		return
	}
	if text(o, "apiError") == "usage_limit_reached" {
		recordLimitHit(st, o)
		return
	}
	u := object(m, "usage")
	if u == nil || text(m, "model") == "<synthetic>" {
		return
	}
	entry := text(o, "entrypoint")
	if entry == "" {
		entry = "cli"
	}
	hour := count(object(u, "cache_creation"), "ephemeral_1h_input_tokens")
	write, hour := splitCacheWrite(count(u, "cache_creation_input_tokens"), hour)
	r := record{
		Surface: claudeSurface(entry), Input: count(u, "input_tokens"), Output: count(u, "output_tokens"),
		CacheRead: count(u, "cache_read_input_tokens"), CacheWrite: write, CacheHour: hour,
		Tier: tierOf(text(u, "service_tier")), UID: text(m, "id"),
		Session: text(o, "sessionId"), Project: text(o, "cwd"), Subagent: o["isSidechain"] == true,
	}
	emit(out, r, o["timestamp"], m["model"], "anthropic")
}

// recordLimitHit remembers a request that a plan limit rejected, once per
// (limit, reset) within the file.
func recordLimitHit(st *parseState, o map[string]any) {
	info := object(object(o, "apiErrorParams"), "rate_limit_info")
	when := millis(o["timestamp"])
	if info == nil || when <= 0 {
		return
	}
	hit := limitHit{Time: when, Kind: text(info, "rateLimitType"), Resets: millis(info["resetsAt"])}
	for _, seen := range st.Hits {
		if seen.Kind == hit.Kind && seen.Resets == hit.Resets {
			return
		}
	}
	st.Hits = append(st.Hits, hit)
}

package logs

import (
	"math"
	"strconv"
	"strings"

	"agenttricks/internal/usage"
)

// codexSurfaces maps substrings of the session originator to surfaces; the
// first match wins.
var codexSurfaces = []struct {
	needle  string
	surface usage.Surface
}{
	{"desktop", usage.SurfaceDesktop},
	{"vscode", usage.SurfaceIDE},
	{"ios", usage.SurfaceRemote},
	{"remote", usage.SurfaceRemote},
	{"exec", usage.SurfaceExec},
}

func parseCodex(line []byte, st *parseState, out *[]record) {
	head := line[:min(len(line), 200)]
	switch {
	case has(head, `"token_count"`):
		codexTokenCount(line, st, out)
	case has(head, `"turn_context"`):
		payload := object(decode(line), "payload")
		if model := text(payload, "model"); model != "" {
			st.Model = model
		}
		if st.Project == "" {
			st.Project = text(payload, "cwd")
		}
	case has(head, `"session_meta"`) && st.Surface == "":
		codexSessionMeta(line, st)
	}
}

func codexSessionMeta(line []byte, st *parseState) {
	payload := object(decode(line), "payload")
	origin := strings.ToLower(text(payload, "originator"))
	st.Surface = string(usage.SurfaceCLI)
	for _, candidate := range codexSurfaces {
		if strings.Contains(origin, candidate.needle) {
			st.Surface = string(candidate.surface)
			break
		}
	}
	st.Session = text(payload, "id")
	if st.Session == "" {
		st.Session = text(payload, "session_id")
	}
	st.Project = text(payload, "cwd")
	st.Subagent = object(object(payload, "source"), "subagent") != nil
}

func codexTokenCount(line []byte, st *parseState, out *[]record) {
	o := decode(line)
	if o == nil {
		return
	}
	p := object(o, "payload")
	// Limits with another id belong to one model or feature, not to the plan.
	if limits := object(p, "rate_limits"); limits != nil {
		id, hasID := limits["limit_id"]
		if (!hasID || id == nil || id == "codex") && (truthy(limits["primary"]) || truthy(limits["secondary"])) {
			st.Plan = true
			codexWindows(st, millis(o["timestamp"]), limits, codexCredits(object(limits, "credits")))
		}
	}
	info := object(p, "info")
	if info == nil {
		return
	}
	var total int64
	if running := object(info, "total_token_usage"); running != nil {
		total = count(running, "total_tokens")
	}
	last := object(info, "last_token_usage")
	// Codex repeats token_count events; the running total moves only when a
	// request completes.
	if last == nil || (st.HasTotal && total == st.Total) {
		return
	}
	st.Total, st.HasTotal = total, true
	cached, written := count(last, "cached_input_tokens"), count(last, "cache_write_input_tokens")
	surface := st.Surface
	if surface == "" {
		surface = string(usage.SurfaceCLI)
	}
	output := count(last, "output_tokens")
	r := record{
		Surface: surface, Input: max(count(last, "input_tokens")-cached-written, 0), Output: output,
		CacheRead: cached, CacheWrite: written, Reasoning: min(count(last, "reasoning_output_tokens"), output),
		Session: st.Session, Project: st.Project, Subagent: st.Subagent,
	}
	if st.Plan {
		r.Billing = string(usage.BillingSubscription)
	}
	// A running total never repeats within a session, so a copy of the same
	// request in another file or another data directory shares this key.
	if st.Session != "" && total > 0 {
		r.UID = st.Session + ":" + strconv.FormatInt(total, 10)
	}
	emit(out, r, o["timestamp"], st.Model, "openai")
}

// codexWindows records each limit window of a limits object whenever it
// differs from the last record. Codex repeats the limits with every request,
// so only changes are kept.
func codexWindows(st *parseState, when int64, limits map[string]any, credits *creditRecord) {
	if when <= 0 {
		return
	}
	plan := text(limits, "plan_type")
	for _, key := range []string{"primary", "secondary"} {
		w := object(limits, key)
		if w == nil {
			continue
		}
		minutes, ok1 := number(w, "window_minutes")
		used, ok2 := number(w, "used_percent")
		resets, ok3 := number(w, "resets_at")
		if !ok1 || !ok2 || !ok3 || minutes <= 0 || used < 0 || resets < 0 {
			continue
		}
		id := strconv.Itoa(int(minutes))
		state := windowKey{Plan: plan, Used: used, Resets: int64(math.Floor(resets / 60))}
		if credits != nil {
			state.HasCredits, state.Credits = true, *credits
		}
		if previous, seen := st.LastLimit[id]; seen && previous == state {
			continue
		}
		if st.LastLimit == nil {
			st.LastLimit = map[string]windowKey{}
		}
		st.LastLimit[id] = state
		st.Windows = append(st.Windows, limitWindow{Time: when, Plan: plan, Minutes: int(minutes), Used: used, Resets: int64(resets), Credits: credits})
	}
}

// codexCredits reads the credits object; nil when the log has none. The balance
// may be a number or a numeric string.
func codexCredits(c map[string]any) *creditRecord {
	if c == nil {
		return nil
	}
	r := &creditRecord{Has: c["has_credits"] == true, Unlimited: c["unlimited"] == true}
	switch v := c["balance"].(type) {
	case float64:
		r.Balance, r.HasBalance = v, true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			r.Balance, r.HasBalance = f, true
		}
	}
	if math.IsNaN(r.Balance) || math.IsInf(r.Balance, 0) {
		r.Balance, r.HasBalance = 0, false
	}
	return r
}

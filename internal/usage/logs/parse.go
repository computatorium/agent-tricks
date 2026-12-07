package logs

import (
	"bytes"
	"encoding/json"
	"math"
	"time"

	"agenttricks/internal/usage/provider"
)

// record is one parsed request as kept in the cache. It is flat and uses short
// JSON names because a busy machine holds hundreds of thousands of them.
type record struct {
	Time       int64   `json:"t"` // milliseconds since the epoch
	Surface    string  `json:"s,omitempty"`
	Provider   string  `json:"p"`
	Model      string  `json:"m"`
	Input      int64   `json:"i,omitempty"`
	Output     int64   `json:"o,omitempty"`
	CacheRead  int64   `json:"cr,omitempty"`
	CacheWrite int64   `json:"cw,omitempty"`
	CacheHour  int64   `json:"ch,omitempty"`
	Reasoning  int64   `json:"r,omitempty"`
	Cost       float64 `json:"c,omitempty"`
	HasCost    bool    `json:"hc,omitempty"`
	Tier       string  `json:"tier,omitempty"`
	UID        string  `json:"u,omitempty"`
	Session    string  `json:"se,omitempty"`
	Project    string  `json:"pr,omitempty"`
	Billing    string  `json:"b,omitempty"`
	Subagent   bool    `json:"sa,omitempty"`
}

// limitWindow is a Codex plan limit window as recorded when it changed.
type limitWindow struct {
	Time    int64         `json:"t"` // milliseconds
	Plan    string        `json:"plan,omitempty"`
	Minutes int           `json:"min"`
	Used    float64       `json:"used"`
	Resets  int64         `json:"resets"` // seconds
	Credits *creditRecord `json:"-"`      // what Codex logged with the limits; kept in the cache by the compact encoding
}

// creditRecord is the credits object of Codex's rate limits.
type creditRecord struct {
	Has        bool
	Unlimited  bool
	Balance    float64
	HasBalance bool
}

// limitHit is a Claude request that a plan limit rejected.
type limitHit struct {
	Time   int64  `json:"t"` // milliseconds
	Kind   string `json:"kind"`
	Resets int64  `json:"resets"` // milliseconds
}

// windowKey is what identifies a recorded Codex window between requests. The
// reset time moves by a few seconds between requests, so it is kept in minutes.
type windowKey struct {
	Credits    creditRecord `json:"credits"`
	HasCredits bool         `json:"has_credits,omitempty"`
	Plan       string       `json:"plan"`
	Used       float64      `json:"used"`
	Resets     int64        `json:"resets"`
}

// copilotRequest is what a Copilot chat log says about a request before its
// result arrives.
type copilotRequest struct {
	ID    string `json:"id"`
	Time  int64  `json:"t"`
	Model string `json:"m"`
}

// parseState persists per file across incremental reads.
type parseState struct {
	Model     string               `json:"model,omitempty"`
	Surface   string               `json:"surface,omitempty"`
	Session   string               `json:"session,omitempty"`
	Project   string               `json:"project,omitempty"`
	Subagent  bool                 `json:"subagent,omitempty"`
	Plan      bool                 `json:"plan,omitempty"` // the log carries plan rate limits: subscription use
	Total     int64                `json:"total,omitempty"`
	HasTotal  bool                 `json:"has_total,omitempty"`
	LastLimit map[string]windowKey `json:"last,omitempty"`
	Windows   []limitWindow        `json:"-"` // the cache stores them compactly, beside the state
	Hits      []limitHit           `json:"hits,omitempty"`
	Head      uint32               `json:"head,omitempty"`     // fingerprint of the file's first HeadLen bytes
	HeadLen   int                  `json:"head_len,omitempty"` // tells a replaced file from an appended one
	Requests  []copilotRequest     `json:"requests,omitempty"`
}

// clone copies what a read mutates, so records already handed to readers stay
// unchanged.
func (s parseState) clone() parseState {
	if s.LastLimit != nil {
		last := make(map[string]windowKey, len(s.LastLimit))
		for key, value := range s.LastLimit {
			last[key] = value
		}
		s.LastLimit = last
	}
	return s
}

// lineParser parses one line of an append-only log; wholeParser a complete file.
type lineParser func(line []byte, st *parseState, out *[]record)
type wholeParser func(data []byte, st *parseState, out *[]record)

// millis reads a time from seconds, milliseconds or ISO 8601; 0 when unknown.
func millis(value any) int64 {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0
		}
		if v > 1e11 {
			return int64(v)
		}
		return int64(v * 1000)
	case string:
		return isoMillis(v)
	}
	return 0
}

var isoLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999", "2006-01-02"}

func isoMillis(text string) int64 {
	for _, layout := range isoLayouts {
		if t, err := time.ParseInLocation(layout, text, time.Local); err == nil && t.UnixMilli() > 0 {
			return t.UnixMilli()
		}
	}
	return 0
}

// maxCount caps every token field so that a sum of several, and of many
// requests, cannot overflow an int64.
const maxCount = 1 << 40

// count reads a positive whole number field; anything else is 0.
func count(m map[string]any, key string) int64 {
	v, ok := m[key].(float64)
	if !ok || v <= 0 || v != math.Trunc(v) || v > maxCount {
		return 0
	}
	return int64(v)
}

// number reads a finite number field.
func number(m map[string]any, key string) (float64, bool) {
	v, ok := m[key].(float64)
	return v, ok && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func text(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func object(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

// decode parses a log line as a JSON object; nil for anything else.
func decode(line []byte) map[string]any {
	var o map[string]any
	if err := json.Unmarshal(line, &o); err != nil {
		return nil
	}
	return o
}

// providerOf names the provider from the model's family, else from hint.
func providerOf(model, hint string) string { return provider.Of(model, hint) }

// emit appends the request unless it has no usable time.
func emit(out *[]record, r record, rawTime any, model any, hint any) {
	r.Time = millis(rawTime)
	if r.Time <= 0 {
		return
	}
	r.Model, _ = model.(string)
	if r.Model == "" {
		r.Model = "unknown"
	}
	h, _ := hint.(string)
	r.Provider = providerOf(r.Model, h)
	*out = append(*out, r)
}

// splitCacheWrite separates 1-hour prompt-cache writes from the rest.
func splitCacheWrite(total, hour int64) (rest, hourly int64) {
	return max(total-hour, 0), hour
}

// has reports whether line contains every needle; the cheap test that keeps
// most lines away from the JSON decoder.
func has(line []byte, needles ...string) bool {
	for _, needle := range needles {
		if !bytes.Contains(line, []byte(needle)) {
			return false
		}
	}
	return true
}

// tierOf keeps a service tier only when it is not the standard one.
func tierOf(tier string) string {
	if tier == "standard" || tier == "default" || tier == "auto" {
		return ""
	}
	return tier
}

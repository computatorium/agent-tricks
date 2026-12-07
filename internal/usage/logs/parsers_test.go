package logs

import (
	"slices"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func TestPiReadsAssistantUsage(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl",
		obj{"type": "session", "id": "sess-1", "cwd": "/work/project"},
		obj{"type": "message", "message": obj{"role": "user", "content": `the word "usage" alone is not usage`}},
		obj{"type": "message", "message": obj{"role": "assistant", "model": "claude-x", "provider": "anthropic",
			"responseId": "r1", "timestamp": 1_700_000_000_000,
			"usage": obj{"input": 10, "output": 20, "cacheRead": 30, "cacheWrite": 40, "cacheWrite1h": 15,
				"reasoning": 5, "cost": obj{"total": 0.5}}}})
	events := eventsOf(e.scan(t, false))
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	got := events[0]
	if got.Input != 10 || got.Output != 20 || got.CacheRead != 30 || got.CacheWrite != 25 || got.CacheWrite1h != 15 {
		t.Errorf("tokens = %+v", got)
	}
	if got.Time.Unix() != 1_700_000_000 || !got.HasCost || got.Cost != 0.5 {
		t.Errorf("time or cost = %v %v %v", got.Time, got.HasCost, got.Cost)
	}
	if got.Session != "sess-1" || got.Project != "/work/project" || got.Reasoning != 5 || got.Provider != "anthropic" {
		t.Errorf("metadata = %+v", got)
	}
	if got.Root != e.path(".pi/agent") || got.Billing != usage.BillingUnknown || got.Surface != usage.SurfaceCLI {
		t.Errorf("root, billing or surface = %q %q %q", got.Root, got.Billing, got.Surface)
	}
}

func TestPiSubagentRun(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/s/abc/run-0/session.jsonl", piRow("r1"))
	e.appendJSONL(t, ".pi/agent/sessions/p/main.jsonl", piRow("r2"))
	for _, ev := range eventsOf(e.scan(t, false)) {
		if want := ev.UID == "r1"; ev.Subagent != want {
			t.Errorf("%s subagent = %v, want %v", ev.UID, ev.Subagent, want)
		}
	}
}

func TestClaudeKeepsTheFinishedCopyOfAStreamedMessage(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", claudeRow("m1", 2), claudeRow("m1", 50))
	e.appendJSONL(t, ".claude/projects/p/resumed.jsonl", claudeRow("m1", 50))
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", obj{"type": "assistant",
		"message": obj{"id": "m2", "model": "<synthetic>", "usage": obj{"output_tokens": 1}}})
	events := eventsOf(e.scan(t, false))
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	got := events[0]
	if got.Output != 50 || got.CacheRead != 7 || got.CacheWrite != 5 || got.CacheWrite1h != 4 || got.Surface != usage.SurfaceDesktop {
		t.Errorf("event = %+v", got)
	}
}

func TestClaudeSurfacesAndMetadata(t *testing.T) {
	cases := []struct {
		entry   string
		surface usage.Surface
	}{
		{"cli", usage.SurfaceCLI}, {"claude-vscode", usage.SurfaceIDE}, {"sdk-ts", usage.SurfaceSDK},
		{"claude-desktop", usage.SurfaceDesktop}, {"", usage.SurfaceCLI},
	}
	for _, tc := range cases {
		t.Run(tc.entry, func(t *testing.T) {
			e := newEnv(t)
			row := claudeRow("m1", 3)
			row["entrypoint"], row["sessionId"], row["cwd"], row["isSidechain"] = tc.entry, "s-1", "/w", true
			row["message"].(obj)["usage"].(obj)["service_tier"] = "priority"
			e.appendJSONL(t, ".claude/projects/p/a.jsonl", row)
			ev := eventsOf(e.scan(t, false))[0]
			if ev.Surface != tc.surface || ev.Session != "s-1" || ev.Project != "/w" || !ev.Subagent || ev.ServiceTier != "priority" {
				t.Errorf("event = %+v", ev)
			}
		})
	}
}

func TestClaudeStandardServiceTierIsEmpty(t *testing.T) {
	e := newEnv(t)
	row := claudeRow("m1", 3)
	row["message"].(obj)["usage"].(obj)["service_tier"] = "standard"
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", row)
	if tier := eventsOf(e.scan(t, false))[0].ServiceTier; tier != "" {
		t.Errorf("tier = %q", tier)
	}
}

func TestCodexCountsEachRequestOnce(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".codex/sessions/2026/01/02/rollout-a.jsonl",
		obj{"type": "session_meta", "payload": obj{"originator": "Codex Desktop", "id": "thread-1", "cwd": "/w",
			"source": obj{"subagent": obj{"other": "guardian"}}}},
		obj{"type": "turn_context", "payload": obj{"model": "gpt-x"}},
		codexCount(110, 100, 60, 10), codexCount(110, 100, 60, 10), // repeated event, same running total
		obj{"type": "turn_context", "payload": obj{"model": "gpt-y"}},
		codexCount(230, 100, 0, 20))
	// The same rollout can exist in both folders; it must count once.
	e.appendJSONL(t, ".codex/archived_sessions/rollout-a.jsonl",
		obj{"type": "turn_context", "payload": obj{"model": "gpt-x"}}, codexCount(110, 100, 60, 10))
	events := eventsOf(e.scan(t, false))
	type row struct {
		model                string
		input, cache, output int64
	}
	var got []row
	for _, ev := range events {
		got = append(got, row{ev.Model, ev.Input, ev.CacheRead, ev.Output})
		if ev.Surface != usage.SurfaceDesktop || ev.Session != "thread-1" || ev.Project != "/w" || !ev.Subagent {
			t.Errorf("metadata = %+v", ev)
		}
	}
	want := []row{{"gpt-x", 40, 60, 10}, {"gpt-y", 100, 0, 20}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestCodexSurfaces(t *testing.T) {
	cases := map[string]usage.Surface{
		"codex-tui": usage.SurfaceCLI, "codex_exec": usage.SurfaceExec, "codex_vscode": usage.SurfaceIDE,
		"codex_chatgpt_ios_remote": usage.SurfaceRemote, "codex_work_desktop": usage.SurfaceDesktop,
	}
	for origin, want := range cases {
		t.Run(origin, func(t *testing.T) {
			e := newEnv(t)
			e.appendJSONL(t, ".codex/sessions/rollout-a.jsonl",
				obj{"type": "session_meta", "payload": obj{"originator": origin}}, codexCount(5, 5, 0, 1))
			if got := eventsOf(e.scan(t, false))[0].Surface; got != want {
				t.Errorf("surface = %q, want %q", got, want)
			}
		})
	}
}

func TestCodexReasoningAndBilling(t *testing.T) {
	e := newEnv(t)
	row := codexCount(10, 8, 2, 5)
	payload := row["payload"].(obj)
	payload["info"].(obj)["last_token_usage"].(obj)["reasoning_output_tokens"] = 3
	payload["info"].(obj)["last_token_usage"].(obj)["cache_write_input_tokens"] = 1
	payload["rate_limits"] = obj{"limit_id": "codex", "primary": obj{"used_percent": 1.0, "window_minutes": 300, "resets_at": 1}}
	e.appendJSONL(t, ".codex/sessions/rollout-a.jsonl", row)
	ev := eventsOf(e.scan(t, false))[0]
	if ev.Reasoning != 3 || ev.Input != 5 || ev.CacheWrite != 1 || ev.Billing != usage.BillingSubscription {
		t.Errorf("event = %+v", ev)
	}
}

func TestCodexLimitRecordsKeepChangesOnly(t *testing.T) {
	limits := func(used float64, resets int64, id any) obj {
		l := obj{"primary": obj{"used_percent": used, "window_minutes": 300, "resets_at": resets},
			"secondary": obj{"used_percent": 5.0, "window_minutes": 10080, "resets_at": 99999}, "plan_type": "plus"}
		if id != nil {
			l["limit_id"] = id
		}
		return l
	}
	row := func(l obj) obj {
		return obj{"timestamp": "2026-01-02T03:04:05.000Z", "type": "event_msg", "payload": obj{"type": "token_count", "rate_limits": l}}
	}
	e := newEnv(t)
	e.appendJSONL(t, ".codex/sessions/rollout-a.jsonl",
		row(limits(12, 6000, nil)), row(limits(12, 6003, "codex")), // reset moves by seconds: not a change
		row(limits(15, 6003, "codex")), row(limits(80, 6003, "codex_other"))) // another limit id is not the plan's
	samples := e.scan(t, false).LimitSamples()
	if len(samples) != 3 {
		t.Fatalf("got %d samples, want 3: %+v", len(samples), samples)
	}
	if samples[0].Plan != "plus" || samples[0].Minutes != 300 || samples[0].UsedPercent != 12 || samples[0].Provider != "openai" {
		t.Errorf("first sample = %+v", samples[0])
	}
	if samples[2].UsedPercent != 15 || samples[2].Resets.Unix() != 6003 {
		t.Errorf("last sample = %+v", samples[2])
	}
}

func TestClaudeLimitHitsOncePerWindow(t *testing.T) {
	hit := func(ts, kind string, resets float64) obj {
		return obj{"type": "assistant", "timestamp": ts, "apiError": "usage_limit_reached",
			"apiErrorParams": obj{"rate_limit_info": obj{"rateLimitType": kind, "resetsAt": resets}},
			"message":        obj{"model": "claude-x", "usage": obj{"output_tokens": 1}}}
	}
	e := newEnv(t)
	e.appendJSONL(t, ".claude/projects/a/s.jsonl", hit("2026-01-02T03:10:00Z", "five_hour", 1_800_000_000), hit("2026-01-02T03:11:00Z", "five_hour", 1_800_000_000))
	e.appendJSONL(t, ".claude/projects/b/s.jsonl", hit("2026-01-02T03:05:00Z", "five_hour", 1_800_000_000), hit("2026-01-02T03:20:00Z", "seven_day", 1_800_100_000))
	s := e.scan(t, false)
	hits := s.LimitHits()
	if len(hits) != 2 || len(s.Events()) != 0 {
		t.Fatalf("hits = %+v, events = %d", hits, len(s.Events()))
	}
	if hits[0].Kind != "five_hour" || hits[0].Time.UTC().Minute() != 5 || hits[0].Minutes != usage.SessionMinutes || hits[0].Provider != "anthropic" {
		t.Errorf("first hit = %+v", hits[0])
	}
	if hits[1].Kind != "seven_day" || hits[1].Minutes != usage.WeekMinutes {
		t.Errorf("second hit = %+v", hits[1])
	}
}

func TestSameFileNameInTwoProjectsCountsTwice(t *testing.T) {
	e := newEnv(t)
	for project, uid := range map[string]string{"a": "m1", "b": "m2"} {
		e.appendJSONL(t, ".claude/projects/"+project+"/session.jsonl", claudeRow(uid, 1))
	}
	if n := len(e.scan(t, false).Events()); n != 2 {
		t.Errorf("got %d events, want 2", n)
	}
}

func TestGeminiReadsAWholeChatFile(t *testing.T) {
	e := newEnv(t)
	e.writeFile(t, ".gemini/tmp/project/chats/session-1.json", []byte(`{"sessionId":"g-sess","messages":[
		{"type":"user","content":"hi"},
		{"id":"g1","timestamp":"2026-01-02T03:04:05Z","model":"gemini-x","tokens":{"input":100,"cached":30,"output":5,"thoughts":2}},
		{"id":"g2","timestamp":"2026-01-02T03:04:06Z","tokens":{"input":1}}]}`))
	events := eventsOf(e.scan(t, false))
	if len(events) != 2 {
		t.Fatalf("got %d events", len(events))
	}
	got := events[0]
	if got.Provider != "google" || got.Input != 70 || got.CacheRead != 30 || got.Output != 7 || got.Reasoning != 2 || got.Session != "g-sess" {
		t.Errorf("event = %+v", got)
	}
	if events[1].Model != "gemini" {
		t.Errorf("default model = %q", events[1].Model)
	}
}

func TestMalformedLinesAreSkipped(t *testing.T) {
	e := newEnv(t)
	e.writeFile(t, ".pi/agent/sessions/p/a.jsonl", []byte("{\"usage\": broken\n[1, \"usage\"]\n\"usage\"\n\xff\xfe\"usage\"\n"))
	if n := len(e.scan(t, false).Events()); n != 0 {
		t.Errorf("got %d events", n)
	}
}

func TestFieldsOfTheWrongTypeNeverCrash(t *testing.T) {
	message := func(field string, value any) string {
		m := `{"type":"message","message":{"role":"assistant","timestamp":1700000000000,"model":"m","usage":{"input":1}}}`
		switch field {
		case "model":
			m = `{"type":"message","message":{"role":"assistant","timestamp":1700000000000,"model":` + value.(string) + `,"usage":{"input":1}}}`
		case "provider":
			m = `{"type":"message","message":{"role":"assistant","timestamp":1700000000000,"model":"m","provider":` + value.(string) + `,"usage":{"input":1}}}`
		case "responseId":
			m = `{"type":"message","message":{"role":"assistant","timestamp":1700000000000,"model":"m","responseId":` + value.(string) + `,"usage":{"input":1}}}`
		case "timestamp":
			m = `{"type":"message","message":{"role":"assistant","timestamp":` + value.(string) + `,"model":"m","usage":{"input":1}}}`
		case "usage":
			m = `{"type":"message","message":{"role":"assistant","timestamp":1700000000000,"model":"m","usage":` + value.(string) + `}}`
		}
		return m + "\n"
	}
	e := newEnv(t)
	var pi string
	for _, c := range []struct{ field, value string }{
		{"model", "123"}, {"provider", `["x"]`}, {"responseId", "[]"}, {"timestamp", "Infinity"}, {"timestamp", "1e400"},
		{"timestamp", "null"}, {"usage", `{"input":"many","cost":"free"}`},
	} {
		pi += message(c.field, c.value)
	}
	e.writeFile(t, ".pi/agent/sessions/p/a.jsonl", []byte(pi))
	e.writeFile(t, ".gemini/tmp/p/chats/session-1.json", []byte(`{"messages": 5}`))
	e.writeFile(t, ".codex/sessions/rollout-a.jsonl", []byte(
		`{"type":"turn_context","payload":7}`+"\n"+`{"type":"session_meta","payload":{"originator":9}}`+"\n"+
			`{"timestamp":"2026-01-02T03:04:05Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":[],"last_token_usage":{"input_tokens":null}},"rate_limits":{"primary":{"used_percent":"lots","window_minutes":"x","resets_at":{}}}}}`+"\n"))
	s := e.scan(t, false)
	pis := 0
	for _, ev := range s.Events() {
		if ev.Time.IsZero() || ev.Model == "" {
			t.Errorf("unusable event %+v", ev)
		}
		if ev.Harness == "pi" {
			pis++
		}
	}
	if pis != 4 { // model 123, provider, responseId and the wrong-typed usage keep a usable time
		t.Errorf("got %d pi events, want 4", pis)
	}
}

func TestTimestampForms(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  int64 // seconds; 0 means dropped
	}{
		{"seconds", 1_700_000_000, 1_700_000_000},
		{"milliseconds", 1_700_000_000_000, 1_700_000_000},
		{"iso", "2026-01-02T03:04:05Z", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Unix()},
		{"iso offset", "2026-01-02T05:04:05+02:00", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Unix()},
		{"bool", true, 0}, {"zero", 0, 0}, {"garbage", "yesterday", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			row := piRow("r1")
			row["message"].(obj)["timestamp"] = tc.value
			e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", row)
			events := eventsOf(e.scan(t, false))
			if tc.want == 0 {
				if len(events) != 0 {
					t.Errorf("got %d events, want none", len(events))
				}
				return
			}
			if len(events) != 1 || events[0].Time.Unix() != tc.want {
				t.Errorf("events = %+v, want time %d", events, tc.want)
			}
		})
	}
}

func TestCopilotChatSessionLog(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".config/Code/User/workspaceStorage/w1/chatSessions/s1.jsonl",
		obj{"kind": 0, "v": obj{"sessionId": "c-sess", "requests": []any{}}},
		obj{"kind": 2, "k": []any{"requests"}, "v": []any{
			obj{"requestId": "req1", "timestamp": 1_773_101_278_772, "modelId": "copilot/claude-opus-4.6"}}},
		obj{"kind": 2, "k": []any{"requests", 0, "response"}, "v": []any{}},
		obj{"kind": 1, "k": []any{"requests", 0, "result"}, "v": obj{"usage": obj{"promptTokens": 12013, "completionTokens": 156}}},
		obj{"kind": 1, "k": []any{"requests", 7, "result"}, "v": obj{"usage": obj{"promptTokens": 1}}}) // no such request
	e.appendJSONL(t, ".config/Code/User/workspaceStorage/w1/notchat/other.jsonl", piRow("x"))
	s := e.scan(t, false)
	events := s.Events()
	if len(events) != 1 {
		t.Fatalf("got %d events: %+v", len(events), events)
	}
	got := events[0]
	if got.Harness != "copilot" || got.Input != 12013 || got.Output != 156 || got.Model != "claude-opus-4.6" ||
		got.Provider != "anthropic" || got.Session != "c-sess" || got.Surface != usage.SurfaceIDE || got.UID != "req1" {
		t.Errorf("event = %+v", got)
	}
	if got.Time.UnixMilli() != 1_773_101_278_772 {
		t.Errorf("time = %v", got.Time)
	}
}

func TestCodexCreditsRideOnLimitSamples(t *testing.T) {
	cases := []struct {
		name    string
		credits any
		want    []usage.Credit
	}{
		{"balance string", obj{"has_credits": true, "unlimited": false, "balance": "12.5"},
			[]usage.Credit{{Kind: usage.CreditUsage, Unit: "credits", HasEnabled: true, Enabled: true, Balance: 12.5, HasBalance: true}}},
		{"balance number", obj{"has_credits": false, "balance": 3.0},
			[]usage.Credit{{Kind: usage.CreditUsage, Unit: "credits", HasEnabled: true, Balance: 3, HasBalance: true}}},
		{"unlimited", obj{"has_credits": true, "unlimited": true, "balance": nil},
			[]usage.Credit{{Kind: usage.CreditUsage, Unit: "credits", HasEnabled: true, Enabled: true, Note: "unlimited"}}},
		{"unreadable balance", obj{"has_credits": "yes", "balance": "lots"},
			[]usage.Credit{{Kind: usage.CreditUsage, Unit: "credits", HasEnabled: true}}},
		{"infinite balance", obj{"has_credits": true, "balance": "Inf"},
			[]usage.Credit{{Kind: usage.CreditUsage, Unit: "credits", HasEnabled: true, Enabled: true}}},
		{"absent", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			limits := obj{"primary": obj{"used_percent": 1.0, "window_minutes": 300, "resets_at": 100}, "plan_type": "plus"}
			if tc.credits != nil {
				limits["credits"] = tc.credits
			}
			e.appendJSONL(t, ".codex/sessions/rollout-a.jsonl", obj{"timestamp": "2026-01-02T03:04:05Z", "type": "event_msg",
				"payload": obj{"type": "token_count", "rate_limits": limits}})
			limits["credits"] = obj{"has_credits": true, "balance": 42}
			e.appendJSONL(t, ".codex/sessions/rollout-a.jsonl", obj{"timestamp": "2026-01-02T03:04:06Z", "type": "event_msg",
				"payload": obj{"type": "token_count", "rate_limits": limits}})
			for _, useCache := range []bool{false, true, true} { // the third store reopens the compact cache
				s := e.scan(t, useCache)
				if err := s.Save(); err != nil {
					t.Fatal(err)
				}
				samples := s.LimitSamples()
				if len(samples) != 2 || !slices.Equal(samples[0].Credits, tc.want) || len(samples[1].Credits) != 1 || samples[1].Credits[0].Balance != 42 {
					t.Fatalf("cache=%v samples = %+v, want credits %+v", useCache, samples, tc.want)
				}
			}
		})
	}
}

func TestCompactCacheKeepsEveryField(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/s/abc/run-0/session.jsonl",
		obj{"type": "session", "id": "sess", "cwd": "/w"},
		obj{"type": "message", "message": obj{"role": "assistant", "model": "claude-x", "provider": "anthropic", "responseId": "r1",
			"timestamp": 1_700_000_000_123, "usage": obj{"input": 1, "output": 9, "cacheRead": 3, "cacheWrite": 5, "cacheWrite1h": 2, "reasoning": 4, "cost": 0.25}}})
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", func() obj {
		row := claudeRow("m1", 7)
		row["message"].(obj)["usage"].(obj)["service_tier"] = "flex"
		return row
	}())
	first := e.scan(t, true)
	want := first.Events()
	if err := first.Save(); err != nil {
		t.Fatal(err)
	}
	got := e.open(t, true).Events()
	if !slices.EqualFunc(got, want, func(a, b usage.Event) bool { return a == b }) || len(got) != 2 {
		t.Errorf("events after the cache round trip differ:\n got %+v\nwant %+v", got, want)
	}
}

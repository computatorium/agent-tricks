package host

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPiInvocation(t *testing.T) {
	info := piAdapter()
	if !info.ReadOnly || info.WorkspaceWrite || info.SkillCommand != "/ax or /skill:ax" {
		t.Fatalf("unexpected Pi capabilities: %+v", info.Info)
	}
	home := t.TempDir()
	if got, want := info.skillDir(home), filepath.Join(home, ".pi", "agent", "skills"); got != want {
		t.Fatalf("skill directory = %q, want %q", got, want)
	}
	custom := filepath.Join(home, "custom Pi directory")
	t.Setenv("PI_CODING_AGENT_DIR", custom)
	if got, want := info.envSkillDir(), filepath.Join(custom, "skills"); got != want {
		t.Fatalf("skill directory override = %q, want %q", got, want)
	}
	extensionPath := filepath.Join(custom, "extensions", "ax.ts")
	if got := info.extraFiles(info.envSkillDir())[extensionPath]; !strings.Contains(got, `pi.registerCommand("ax"`) {
		t.Fatalf("Pi extension is missing from %q", extensionPath)
	}

	request := Request{
		Prompt: "@file.txt\n--thinking max\n$(echo shell syntax)",
		Model:  "team/Model:Revision", Provider: "lab", Effort: "xhigh", ReadOnly: true,
	}
	invocation, err := info.build(request)
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{
		"--offline", "--no-session", "--no-approve",
		"--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-themes",
		"--tools", "read,grep,find,ls",
		"--provider", "lab", "--model", "team/Model:Revision", "--thinking", "xhigh",
		"--print", "--mode", "json",
	}
	if invocation.Stdin != request.Prompt || !slices.Equal(invocation.Args, wantArgs) || invocation.Decode == nil {
		t.Fatalf("unexpected Pi invocation: %+v", invocation)
	}
	for _, invalid := range []Request{{Provider: "openai"}, {Effort: "highest"}} {
		if _, err := info.build(invalid); err == nil {
			t.Fatalf("Pi accepted unsupported settings: %+v", invalid)
		}
	}
}

func TestPiPreflightChecksExactModelAndThinking(t *testing.T) {
	const snapshot = `{"type":"response","id":"ax-state","success":true,"data":{"model":{"provider":"lab","id":"team/Model:Revision"},"thinkingLevel":"xhigh"}}`
	request := Request{Model: "team/Model:Revision", Provider: "lab", Effort: "xhigh"}
	if err := checkPiState(strings.NewReader(snapshot), request); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, input, want string
	}{
		{"fuzzy model", strings.Replace(snapshot, "team/Model:Revision", "team/Model:Revision-2", 1), "requested exact model"},
		{"wrong route", strings.Replace(snapshot, "lab", "other", 1), "selected provider"},
		{"clamped effort", strings.Replace(snapshot, "xhigh", "high", 1), "selects thinking level"},
		{"missing state", `{"type":"response","id":"other","success":true}`, "no session state"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := checkPiState(strings.NewReader(test.input), request); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("preflight error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestPiResult(t *testing.T) {
	const success = `
{"type":"session","version":3}
{"type":"agent_start"}
{"type":"message_end","message":{"role":"user","content":"Check the marker."}}
{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"I will inspect it."}]}}
{"type":"message_end","message":{"role":"assistant","provider":"lab","model":"team/Model:Revision","providerThinkingLevel":"native-moderate","thinkingLevel":"medium","stopReason":"stop","content":[{"type":"thinking","thinking":"Do not print this."},{"type":"text","text":"Marker: "},{"type":"text","text":"verified."}]}}
{"type":"agent_end","willRetry":false}
{"type":"agent_settled","aborted":false}
`
	var usage Usage
	request := Request{Model: "team/Model:Revision", Provider: "lab", Effort: "medium",
		OnUsage: func(report Usage) { usage = report }}
	var output strings.Builder
	if err := decodePiResult(strings.NewReader(success), &output, request); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), "Marker: verified.\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
	if usage.ModelID != "team/Model:Revision" || usage.Effort != "native-moderate" {
		t.Fatalf("usage did not report observed model and effort: %+v", usage)
	}
	for _, test := range []struct {
		name, input, want string
	}{
		{"provider error", strings.Replace(success, `"stopReason":"stop"`, `"stopReason":"error","errorMessage":"provider rejected request"`, 1), "provider rejected request"},
		{"incomplete response", strings.Split(success, `{"type":"agent_end"`)[0], "before the run completed"},
		{"retried response", strings.Replace(success, `"willRetry":false`, `"willRetry":true`, 1), "before the run completed"},
		{"aborted response", strings.Replace(success, `"aborted":false`, `"aborted":true`, 1), "aborted"},
		{"model mismatch", strings.Replace(success, "team/Model:Revision", "team/Model:Other", 1), "requested exact model"},
		{"contradictory thinking level", strings.Replace(success, `"thinkingLevel":"medium"`, `"thinkingLevel":"low"`, 1), "requested \"medium\""},
		{"contradictory provider level", strings.Replace(success, `"providerThinkingLevel":"native-moderate","thinkingLevel":"medium"`, `"providerThinkingLevel":"low"`, 1), "requested \"medium\""},
		{"contradictory normalized levels", strings.Replace(success, `"providerThinkingLevel":"native-moderate","thinkingLevel":"medium"`, `"providerThinkingLevel":"low","thinkingLevel":"medium"`, 1), "requested \"medium\""},
		{"empty response", strings.NewReplacer("Marker: ", " ", "verified.", "").Replace(success), "without a final text response"},
	} {
		t.Run(test.name, func(t *testing.T) {
			output.Reset()
			if err := decodePiResult(strings.NewReader(test.input), &output, request); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("decode error = %v, want %q", err, test.want)
			}
			if output.Len() != 0 || usage.ModelID != "" || usage.Effort != "" {
				t.Fatalf("published unsuccessful output: %q, usage %+v", output.String(), usage)
			}
		})
	}
}

func TestPiUsageAcrossToolCallsAndRetries(t *testing.T) {
	const toolCycle = `{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","usage":{"input":5,"output":3,"cacheRead":10,"cacheWrite":4,"cacheWrite1h":2,"reasoning":1}}}` + "\n"
	const failed = `{"type":"message_end","message":{"role":"assistant","stopReason":"error","usage":{"input":8,"output":2}}}` + "\n"
	const ambiguous = `{"type":"message_end","message":{"role":"assistant","stopReason":"error","usage":{"input":0,"output":0}}}` + "\n"
	const retry = `{"type":"agent_end","willRetry":true}` + "\n" + `{"type":"agent_start"}` + "\n"
	const completed = `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"verified"}],"usage":{"input":6,"output":7}}}` + "\n" + `{"type":"agent_end"}`
	for _, test := range []struct {
		name, events    string
		wantCalls       int
		wantIn, wantOut int
	}{
		{"all usage known", toolCycle + failed + retry + completed, 3, 33, 12},
		{"unknown failed attempt", ambiguous + retry + completed, -1, -1, -1},
		{"missing output for completed call", strings.Replace(completed, `,"output":7`, "", 1), 1, 6, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var usage Usage
			var callbacks int
			request := Request{Effort: "medium", OnUsage: func(value Usage) {
				usage = value
				callbacks++
			}}
			if err := decodePiResult(strings.NewReader(test.events), &strings.Builder{}, request); err != nil {
				t.Fatal(err)
			}
			if callbacks != 1 {
				t.Fatalf("usage callbacks = %d, want 1", callbacks)
			}
			if usage.ModelID != "" || usage.Effort != "" {
				t.Fatalf("unexpected observed identity: %+v", usage)
			}
			read := func(value *int) int {
				if value == nil {
					return -1
				}
				return *value
			}
			if calls, input, output := read(usage.ModelCalls), read(usage.InputTokens), read(usage.OutputTokens); calls != test.wantCalls || input != test.wantIn || output != test.wantOut {
				t.Fatalf("usage = (%d calls, %d input, %d output), want (%d, %d, %d)", calls, input, output, test.wantCalls, test.wantIn, test.wantOut)
			}
		})
	}
}

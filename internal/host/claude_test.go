package host

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestClaudeInvocation(t *testing.T) {
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "")
	t.Setenv("ANTHROPIC_BASE_URL", "")
	request := Request{Host: "claude", Provider: "anthropic", Model: "sonnet", Effort: "low", Prompt: "--unsafe\n/ax $(literal)"}
	for _, readOnly := range []bool{false, true} {
		request.ReadOnly = readOnly
		inv, err := Prepare(request)
		if err != nil {
			t.Fatal(err)
		}
		if inv.Stdin != request.Prompt || inv.Decode == nil || slices.Contains(inv.Args, request.Prompt) {
			t.Fatalf("wrong stdin or decoder: %+v", inv)
		}
		for _, flag := range []string{"--print", "--restricted", "--safe-mode", "--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands"} {
			if !slices.Contains(inv.Args, flag) {
				t.Errorf("missing %s in %v", flag, inv.Args)
			}
		}
		flags := strings.Join(inv.Args, " ")
		for _, expected := range []string{"--model sonnet", "--effort low", "--output-format json", "--permission-mode dontAsk", "--permission-prompts none", "--tools Read,Glob,Grep"} {
			if !strings.Contains(flags, expected) {
				t.Errorf("missing %s in %v", expected, inv.Args)
			}
		}
		if strings.Contains(flags, "--allowedTools Edit,Write") == readOnly ||
			strings.Contains(flags, "--tools Read,Glob,Grep,Edit,Write") == readOnly {
			t.Errorf("wrong write tools with read-only=%v: %v", readOnly, inv.Args)
		}
		if strings.Contains(flags, "dangerously-skip-permissions") || strings.Contains(flags, "bypassPermissions") {
			t.Errorf("unsafe invocation: %v", inv.Args)
		}
	}
	bad := request
	bad.Provider = "google"
	if _, err := Prepare(bad); err == nil || !strings.Contains(err.Error(), `provider "google"`) {
		t.Fatalf("unsupported provider returned %v", err)
	}
	bad = request
	bad.Effort = "ultra"
	if _, err := Prepare(bad); err == nil || !strings.Contains(err.Error(), `effort "ultra"`) {
		t.Fatalf("unsupported effort returned %v", err)
	}
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "high")
	if _, err := Prepare(request); err == nil || !strings.Contains(err.Error(), "CLAUDE_CODE_EFFORT_LEVEL") {
		t.Fatalf("effort override returned %v", err)
	}
	t.Setenv("CLAUDE_CODE_EFFORT_LEVEL", "low")
	t.Setenv("ANTHROPIC_BASE_URL", "https://gateway.example.invalid")
	if _, err := Prepare(request); err == nil || !strings.Contains(err.Error(), "ANTHROPIC_BASE_URL") {
		t.Fatalf("custom endpoint with explicit Anthropic route returned %v", err)
	}
}

func TestClaudeSettings(t *testing.T) {
	request := Request{Provider: "anthropic", Model: "sonnet", Effort: "low"}
	const initialized = `{"type":"control_response","response":{"subtype":"success","request_id":"ax-init","response":{"current_permission_mode":"dontAsk","account":{"apiProvider":"firstParty"}}}}`
	const settings = `{"type":"control_response","response":{"subtype":"success","request_id":"ax-settings","response":{"applied":{"model":"claude-sonnet-5-5","effort":"low"}}}}`
	for _, tc := range []struct {
		name, response, want string
	}{
		{"matching alias", initialized + "\n" + settings, ""},
		{"managed effort cap", initialized + "\n" + strings.ReplaceAll(settings, `"low"`, `"medium"`), `unexpected effort "medium"`},
		{"unsupported effort", initialized + "\n" + strings.ReplaceAll(settings, `"low"`, `null`), `unexpected effort ""`},
		{"model overridden", initialized + "\n" + strings.ReplaceAll(settings, "claude-sonnet-5-5", "claude-opus-5-5"), `Claude Code model "claude-opus-5-5"`},
		{"wrong route", strings.ReplaceAll(initialized, "firstParty", "bedrock") + "\n" + settings, `Claude Code provider "bedrock"`},
		{"wrong permission mode", strings.ReplaceAll(initialized, "dontAsk", "bypassPermissions") + "\n" + settings, `permission mode "bypassPermissions"`},
		{"no settings", initialized, "missing Claude Code session initialization or applied settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkClaudeSettings(strings.NewReader(tc.response), request)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestClaudeResult(t *testing.T) {
	const success = `{"type":"result","subtype":"success","is_error":false,"result":"answer","modelUsage":{"claude-sonnet-5-5":{}},"num_turns":4,"usage":{"input_tokens":3,"cache_creation_input_tokens":5,"cache_read_input_tokens":7,"output_tokens":11}}`
	withAuxiliary := strings.Replace(success, `"claude-sonnet-5-5":{}`, `"claude-sonnet-5-5":{},"claude-haiku-5-5":{}`, 1)
	withTwoSonnet := strings.Replace(success, `"claude-sonnet-5-5":{}`, `"claude-sonnet-5-5":{},"claude-sonnet-5-6":{}`, 1)
	for _, tc := range []struct {
		name, result, model, want string
		terminal, metered         bool
		wantModel                 string
	}{
		{"alias", success, "sonnet", "", true, true, "claude-sonnet-5-5"},
		{"explicit context", success, "claude-sonnet-5-5[1m]", "", true, true, "claude-sonnet-5-5[1m]"},
		{"alias with context", success, "sonnet[1m]", "", true, true, "claude-sonnet-5-5[1m]"},
		{"exact model", withTwoSonnet, "claude-sonnet-5-5", "", true, true, "claude-sonnet-5-5"},
		{"auxiliary model", withAuxiliary, "sonnet", "", true, true, "claude-sonnet-5-5"},
		{"ambiguous alias", withTwoSonnet, "sonnet", "", true, true, ""},
		{"ambiguous default", withAuxiliary, "", "", true, true, ""},
		{"wrong exact model", success, "claude-sonnet-5", "unexpected model usage", true, true, ""},
		{"unmetered", `{"type":"result","subtype":"success","is_error":false,"result":"answer"}`, "", "", true, false, ""},
		{"quota", `{"type":"result","subtype":"success","is_error":true,"result":"weekly limit reached"}`, "sonnet", "weekly limit reached", true, false, ""},
		{"host error", `{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["API timed out"]}`, "sonnet", "API timed out", true, false, ""},
		{"missing error state", `{"type":"result","subtype":"success","result":"answer"}`, "", "terminal result", false, false, ""},
		{"unexpected trailing JSON", success + "\n{}", "sonnet", "unexpected data", false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			var calls int
			var usage Usage
			request := Request{Model: tc.model, Effort: "low", OnUsage: func(value Usage) {
				calls++
				usage = value
			}}
			err := decodeClaudeResult(strings.NewReader(tc.result), &output, request)
			if tc.want == "" {
				if err != nil || output.String() != "answer\n" {
					t.Fatalf("expected response, got %q and %v", output.String(), err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || output.Len() > 0 {
				t.Fatalf("expected error %q, got %q and %v", tc.want, output.String(), err)
			}
			if tc.terminal && calls != 1 || !tc.terminal && calls != 0 {
				t.Fatalf("usage callback called %d times", calls)
			}
			if tc.metered {
				if usage.InputTokens == nil || *usage.InputTokens != 15 || usage.OutputTokens == nil || *usage.OutputTokens != 11 {
					t.Fatalf("wrong usage: %+v", usage)
				}
			} else if usage.InputTokens != nil || usage.OutputTokens != nil {
				t.Fatalf("reported unknown tokens as usage: %+v", usage)
			}
			if usage.ModelCalls != nil {
				t.Fatal("num_turns does not establish model calls")
			}
			if usage.ModelID != tc.wantModel || usage.Effort != "" {
				t.Fatalf("usage identity = (%q, %q), want (%q, empty effort)", usage.ModelID, usage.Effort, tc.wantModel)
			}
		})
	}
}

func TestClaudeNextLaunchPreservesContextSuffix(t *testing.T) {
	request := Request{Host: "claude", Model: "sonnet[1m]", Prompt: "first wave", ReadOnly: true}
	request.OnUsage = func(usage Usage) { request.Model = usage.ModelID }
	first, err := Prepare(request)
	if err != nil {
		t.Fatal(err)
	}
	const receipt = `{"type":"result","subtype":"success","is_error":false,"result":"answer","modelUsage":{"claude-sonnet-5-5":{}}}`
	if err := first.Decode(strings.NewReader(receipt), io.Discard); err != nil {
		t.Fatal(err)
	}
	request.Prompt = "second wave"
	second, err := Prepare(request)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(second.Args, "--model")
	if i < 0 || second.Args[i+1] != "claude-sonnet-5-5[1m]" {
		t.Fatalf("second invocation = %q", second.Args)
	}
}

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCursorInvocation(t *testing.T) {
	t.Setenv("CURSOR_API_ENDPOINT", "")
	a := cursorAdapter()
	const prompt = "--force\n'$(literal)'"
	request := Request{Host: "cursor", Provider: "cursor", Model: "sonnet-5.5-thinking", ReadOnly: true, Prompt: prompt}
	invocation, err := prepare(a, request)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--print", "--mode", "ask", "--sandbox", "enabled", "--output-format", "stream-json", "--model", request.Model}
	if !reflect.DeepEqual(invocation.Args, want) || invocation.Stdin != prompt || invocation.Decode == nil {
		t.Fatalf("unexpected invocation: %+v", invocation)
	}
	for _, message := range []string{" \n/shell echo hello", "& run in cloud"} {
		guarded := request
		guarded.Prompt = message
		invocation, err := prepare(a, guarded)
		if err != nil || invocation.Stdin != "Task\n\n"+message {
			t.Fatalf("unexpected prompt framing: %+v, %v", invocation, err)
		}
	}
	for _, tc := range []struct {
		change func(*Request)
		want   string
	}{
		{func(r *Request) { r.ReadOnly = false }, "writable session"},
		{func(r *Request) { r.Effort = "high" }, "select effort"},
		{func(r *Request) { r.Provider = "openai" }, `provider "openai"`},
		{func(r *Request) { r.Prompt = "prompt\x00" }, "NUL"},
	} {
		bad := request
		tc.change(&bad)
		if _, err := prepare(a, bad); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
	t.Setenv("CURSOR_API_ENDPOINT", "https://custom.example.invalid")
	if _, err := prepare(a, request); err == nil || !strings.Contains(err.Error(), "CURSOR_API_ENDPOINT") {
		t.Errorf("expected a route mismatch, got %v", err)
	}
}

func TestCursorLargePromptReachesChild(t *testing.T) {
	if os.Getenv("AX_TEST_CURSOR_STDIN") != "" {
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("%x", sha256.Sum256(input))
		os.Exit(0)
	}
	t.Setenv("CURSOR_API_ENDPOINT", "")
	req := Request{Host: "cursor", ReadOnly: true, Prompt: "--literal\n" + strings.Repeat("é evidence Ω;$(literal)\n", 6000)}
	inv, err := Prepare(req)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-test.run=^TestCursorLargePromptReachesChild$", "--"}, inv.Args...)
	cmd := exec.CommandContext(t.Context(), binary, args...)
	cmd.Env = append(cmd.Environ(), "AX_TEST_CURSOR_STDIN=1")
	cmd.Stdin = strings.NewReader(inv.Stdin)
	out, err := cmd.CombinedOutput()
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(req.Prompt))); err != nil || string(out) != want {
		t.Fatalf("child output = %q, %v; wanted hash %s", out, err, want)
	}
}

func TestCursorModelSelection(t *testing.T) {
	inventory := "Available models\n\nauto - Auto (default)\nsonnet-5.5-thinking - Sonnet 5.5 Thinking (current)\n\nTip: use --model <id> to switch.\ngpt-5.6-sol - Outside inventory\n"
	for _, tc := range []struct {
		id, label string
	}{
		{"auto", "Auto"},
		{"sonnet-5.5-thinking", "Sonnet 5.5 Thinking"},
		{"sonnet-5.5", ""},
		{"sonnet-5.5[effort=xhigh]", ""},
		{"gpt-5.6-sol", ""},
	} {
		label, err := cursorModelLabel(inventory, tc.id)
		if label != tc.label || (err == nil) != (tc.label != "") {
			t.Errorf("model %q = %q, %v; want %q", tc.id, label, err, tc.label)
		}
	}
}

func TestCursorReadOnlyConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", dir)
	const original = `{"version":1,"editor":{"vimMode":true},"approvalMode":"unrestricted","permissions":{"allow":["Read(src/**)"],"deny":["Read(.env*)"]},"network":{"useHttp1ForAgent":true}}`
	path := filepath.Join(dir, "cli-config.json")
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	invocation, err := restrictCursor(context.Background(), "unused", Request{}, Invocation{})
	if err != nil || invocation.Cleanup == nil || len(invocation.Env) != 1 {
		t.Fatalf("configure session: %+v, %v", invocation, err)
	}
	t.Cleanup(invocation.Cleanup)
	overlay := strings.TrimPrefix(invocation.Env[0], "CURSOR_CONFIG_DIR=")
	settings, err := os.ReadFile(filepath.Join(overlay, "cli-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Mode        string `json:"approvalMode"`
		Permissions struct{ Allow, Deny []string }
		Editor      struct{ VimMode bool }
		Network     struct{ UseHTTP1ForAgent bool }
	}
	if err := json.Unmarshal(settings, &config); err != nil {
		t.Fatal(err)
	}
	wantDeny := []string{"Read(.env*)", "Write(**)", "Shell(*)", "Mcp(*:*)", "WebFetch(*)"}
	if config.Mode != "allowlist" || !config.Editor.VimMode || !config.Network.UseHTTP1ForAgent ||
		!reflect.DeepEqual(config.Permissions.Allow, []string{"Read(src/**)"}) || !reflect.DeepEqual(config.Permissions.Deny, wantDeny) {
		t.Fatalf("Cursor overlay did not preserve settings and impose read-only permissions: %s", settings)
	}
	if current, err := os.ReadFile(path); err != nil || string(current) != original {
		t.Fatalf("original configuration changed: %v", err)
	}
	invocation.Cleanup()
	if _, err := os.Stat(overlay); !os.IsNotExist(err) {
		t.Fatalf("temporary launch configuration remained: %v", err)
	}
}

func TestCursorResult(t *testing.T) {
	const initEvent = `{"type":"system","subtype":"init","session_id":"session","model":"Sonnet 5.5 Thinking"}`
	const assistantEvent = `{"type":"assistant","session_id":"session","message":{"role":"assistant","content":[{"type":"text","text":"intermediate"}]}}`
	const resultEvent = `{"type":"result","subtype":"success","is_error":false,"result":"finished","session_id":"session"}`
	const modelID = "sonnet-5.5-thinking"
	const modelLabel = "Sonnet 5.5 Thinking"
	for _, tc := range []struct {
		name, input, id, label, want string
	}{
		{"finished", initEvent + "\n" + assistantEvent + "\n" + resultEvent, modelID, modelLabel, ""},
		{"auto", strings.ReplaceAll(initEvent, modelLabel, "Auto") + "\n" + resultEvent, "auto", "Auto", ""},
		{"truncated", initEvent + "\n" + assistantEvent, modelID, modelLabel, "without a terminal result"},
		{"wrong model", strings.ReplaceAll(initEvent, modelLabel, "Other model") + "\n" + resultEvent, modelID, modelLabel, `reported "Other model"`},
		{"error receipt", `{"type":"result","subtype":"success","is_error":true,"result":"quota reached"}`, modelID, modelLabel, "quota reached"},
		{"duplicate init", initEvent + "\n" + strings.ReplaceAll(initEvent, `"session"`, `"other"`) + "\n" + strings.ReplaceAll(resultEvent, `"session"`, `"other"`), modelID, modelLabel, "duplicate session initialization"},
		{"missing init", assistantEvent + "\n" + resultEvent, modelID, modelLabel, "matching initialized session"},
		{"wrong session", initEvent + "\n" + strings.ReplaceAll(resultEvent, `"session"`, `"old"`), modelID, modelLabel, "matching initialized session"},
		{"trailing event", initEvent + "\n" + resultEvent + "\n{}", modelID, modelLabel, "after its terminal result"},
		{"invalid stream", "unexpected text", modelID, modelLabel, "decode Cursor Agent event"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			var usage Usage
			var calls int
			request := Request{Model: tc.id, OnUsage: func(value Usage) { usage, calls = value, calls+1 }}
			decode := cursorDecoder(request, tc.label)
			err := decode(strings.NewReader(tc.input), &output)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || output.Len() > 0 || calls != 0 {
					t.Fatalf("want %q, got %v, %q and %d usage callbacks", tc.want, err, output.String(), calls)
				}
				return
			}
			if err != nil || output.String() != "finished\n" || calls != 1 {
				t.Fatalf("got %v, %q and %d usage callbacks", err, output.String(), calls)
			}
			if usage.Effort != "" || usage.ModelCalls != nil || usage.InputTokens != nil || usage.OutputTokens != nil {
				t.Fatalf("reported undescribed usage fields: %+v", usage)
			}
			if tc.id == "auto" && usage.ModelID != "" || tc.id != "auto" && usage.ModelID != tc.id {
				t.Fatalf("unexpected model receipt: %+v", usage)
			}
		})
	}
	if err := decodeCursorResult(strings.NewReader(""), io.Discard, Request{}, ""); err == nil {
		t.Error("accepted an empty Cursor response")
	}
}

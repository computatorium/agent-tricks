package host

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOpenCodeInvocation(t *testing.T) {
	req := Request{
		Host: "opencode", ReadOnly: true, Provider: "openrouter",
		Model: "openai/example", Effort: "high", Prompt: "/ax\nA literal task; --auto",
	}
	inv, err := Prepare(req)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"run", "--standalone", "--archived", "--title", "ax", "--agent", "build", "--format", "json", "--model", "openrouter/openai/example#high"}
	if !slices.Equal(inv.Args, want) || inv.Stdin != req.Prompt {
		t.Fatalf("invocation = %+v", inv)
	}
	req.Model = "openai/example#low"
	if _, err := Prepare(req); err == nil {
		t.Fatal("accepted inconsistent effort and variant")
	}
	req.Model, req.ReadOnly = "openai/example", false
	if _, err := Prepare(req); err == nil {
		t.Fatal("accepted workspace write without a bounded edit policy")
	}
}

func TestOpenCodeReadRulesPreserveExistingRestrictions(t *testing.T) {
	got := opencodeReadRules([]opencodeRule{
		{"*", "*", "allow"},
		{"read", "*.env", "ask"},
		{"g*", "secrets/*", "deny"},
		{"read", "secret.txt", "deny"},
		{"shell", "git *", "allow"},
	})
	want := []opencodeRule{
		{"*", "*", "deny"},
		{"read", "*", "allow"}, {"glob", "*", "allow"}, {"grep", "*", "allow"},
		{"read", "*.env", "ask"},
		{"glob", "secrets/*", "deny"}, {"grep", "secrets/*", "deny"},
		{"read", "secret.txt", "deny"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("restrictions = %+v", got)
	}
	t.Setenv(opencodeContentEnv, `{"model":"custom/local","agents":{"build":{"model":"custom/local"}},"providers":{"custom":{"settings":{"baseURL":"http://localhost/v1"}}}}`)
	cfg, err := opencodeConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := enforceOpenCodeReadRules(cfg, got); err != nil {
		t.Fatal(err)
	}
	cmd := []struct {
		Info map[string]json.RawMessage `json:"info"`
	}{{cfg}}
	reply, err := json.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOpenCodePolicies(reply); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg["agents"]), `"model":"custom/local"`) ||
		!strings.Contains(string(cfg["providers"]), "localhost") {
		t.Fatalf("lost host preferences: %s", reply)
	}
	override := strings.Replace(string(reply), `"policies":[`, `"policies":[{"action":"mcp.use","resource":"trusted","effect":"allow"},`, 1)
	if err := checkOpenCodePolicies([]byte(override)); err == nil {
		t.Fatal("accepted a policy that permits MCP")
	}
}

func TestOpenCodeOutputRequiresVerifiedFreshResult(t *testing.T) {
	const events = `{"type":"text","sessionID":"ses_test","part":{"messageID":"m1","text":"intro"}}
{"type":"step_finish","sessionID":"ses_test","part":{"messageID":"m1","reason":"tool-calls"}}
{"type":"text","sessionID":"ses_test","part":{"messageID":"m2","text":"answer"}}
{"type":"step_finish","sessionID":"ses_test","part":{"messageID":"m2","reason":"stop"}}`
	const exported = `{"info":{"id":"ses_test","outcome":"succeeded","tokens":{"input":7,"output":8,"reasoning":9,"cache":{"read":10,"write":11}}},
"messages":[{"type":"user"},{"type":"assistant","id":"m1","agent":"build","model":{"providerID":"custom","id":"local","variant":"medium"},"finish":"tool-calls"},
{"type":"assistant","id":"m2","agent":"build","model":{"providerID":"custom","id":"local","variant":"medium"},"finish":"stop"},
{"type":"idle","outcome":"succeeded"}]}`
	for _, tc := range []struct {
		name, events, exported string
		valid                  bool
	}{
		{"complete", events, exported, true},
		{"partial", strings.Replace(events, `"reason":"stop"`, `"reason":"length"`, 1), exported, false},
		{"native error", `{"type":"error","error":{"message":"model unavailable"}}`, exported, false},
		{"model substitution", events, strings.Replace(exported, `"id":"local"`, `"id":"other"`, 1), false},
		{"variant substitution", events, strings.Replace(exported, `"variant":"medium"`, `"variant":"high"`, 1), false},
		{"inherited conversation", events, strings.Replace(exported, `"messages":[`, `"messages":[{"type":"user"},`, 1), false},
		{"native scope violation", `{"type":"tool_use","sessionID":"ses_test","part":{"tool":"edit"}}` + events, exported, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			var receipt Usage
			req := Request{Provider: "custom", Model: "local", Effort: "medium", OnUsage: func(u Usage) { receipt = u }}
			err := decodeOpenCode(strings.NewReader(tc.events), &out, req, func(id string) ([]byte, error) {
				if id != "ses_test" {
					t.Errorf("exported wrong session %q", id)
				}
				return []byte(tc.exported), nil
			})
			if !tc.valid {
				if err == nil || out.Len() != 0 || receipt.InputTokens != nil {
					t.Fatalf("accepted invalid result, reply %q usage %+v err %v", &out, receipt, err)
				}
				return
			}
			if err != nil || out.String() != "answer\n" || receipt.ModelID != "local" ||
				receipt.Effort != "medium" || receipt.ModelCalls != nil || receipt.InputTokens == nil ||
				*receipt.InputTokens != 28 || receipt.OutputTokens == nil || *receipt.OutputTokens != 17 {
				t.Fatalf("reply %q usage %+v err %v", &out, receipt, err)
			}
		})
	}
	if err := decodeOpenCode(strings.NewReader(""), io.Discard, Request{}, nil); err == nil {
		t.Fatal("accepted an empty event stream")
	}
	req := Request{Provider: "custom", Model: "local#medium"}
	receipt, err := checkOpenCodeExport([]byte(exported), req, "ses_test", "m2")
	if err != nil || receipt.ModelID != "local#medium" {
		t.Fatalf("inline variant was lost from the observed model pin: %+v (%v)", receipt, err)
	}
	req.Model = receipt.ModelID
	inv, err := buildOpenCode(req)
	if err != nil || !slices.Contains(inv.Args, "custom/local#medium") {
		t.Fatalf("inline variant was lost from the next invocation: %+v (%v)", inv, err)
	}
}

func TestOpenCodePreservesModelIDStartingWithRoute(t *testing.T) {
	req := Request{Host: "opencode", ReadOnly: true, Provider: "openrouter", Model: "openrouter/auto", Prompt: "task"}
	inv, err := Prepare(req)
	if err != nil || !slices.Contains(inv.Args, "openrouter/openrouter/auto") {
		t.Fatalf("invocation = %q, %v", inv.Args, err)
	}
	const exported = `{"info":{"id":"ses_test","outcome":"succeeded"},
"messages":[{"type":"user"},{"type":"assistant","id":"m1","agent":"build","model":{"providerID":"openrouter","id":"openrouter/auto"},"finish":"stop"},{"type":"idle","outcome":"succeeded"}]}`
	receipt, err := checkOpenCodeExport([]byte(exported), req, "ses_test", "m1")
	if err != nil || receipt.ModelID != req.Model {
		t.Fatalf("verified receipt = %+v, %v", receipt, err)
	}
	shortened := strings.Replace(exported, `"id":"openrouter/auto"`, `"id":"auto"`, 1)
	if _, err := checkOpenCodeExport([]byte(shortened), req, "ses_test", "m1"); err == nil {
		t.Fatal("accepted a shortened model receipt")
	}
	req.Provider, req.Model = "", "openrouter/openrouter/auto"
	inv, err = Prepare(req)
	if err != nil || !slices.Contains(inv.Args, "openrouter/openrouter/auto") {
		t.Fatalf("qualified selection = %q, %v", inv.Args, err)
	}
}

func TestOpenCodeControlSurfacesStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "opencode")
	const script = "#!/bin/sh\nprintf 'native failure from %s %s\\n' \"$1\" \"$2\" >&2\nexit 23\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"debug", "agents"}, {"debug", "config"}, {"session", "export", "--sanitize", "ses_test"}} {
		_, err := runOpenCodeControl(t.Context(), binary, dir, nil, args...)
		if want := "native failure from " + strings.Join(args[:2], " "); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("command %q: error = %v, want %q", args, err, want)
		}
	}
}

func TestOpenCodeRestrictionProbesRunConcurrently(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "opencode")
	// Each independent probe must start before any of them can finish.
	// The version check may start in a different working directory.
	const script = `#!/bin/sh
cd "${0%/*}" || exit 1
case "$1 $2" in
"--version "*) : > version ;;
"debug config") : > config ;;
"debug agents") : > agents ;;
esac
while [ ! -f version ] || [ ! -f config ] || [ ! -f agents ]; do sleep 0.01; done
case "$1 $2" in
"--version "*) echo "opencode v2.0.0" ;;
"debug config") echo '[{"info":{"policies":[{"action":"mcp.use","resource":"*","effect":"deny"},{"action":"plugin.use","resource":"*","effect":"deny"},{"action":"skill.use","resource":"*","effect":"deny"},{"action":"websearch.use","resource":"*","effect":"deny"}]}}]' ;;
"debug agents") echo '[{"id":"build","mode":"primary","permissions":[{"action":"*","resource":"*","effect":"allow"}]}]' ;;
esac
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 1700*time.Millisecond)
	defer cancel()
	_, err := restrictOpenCode(ctx, binary, Request{Dir: dir}, Invocation{})
	if ctx.Err() != nil {
		t.Fatalf("startup probes did not finish concurrently: %v", err)
	}
	// The fixture cannot apply the profile, so the last step reports that; every probe has run by then.
	if err == nil || !strings.Contains(err.Error(), "did not apply the ax read-only permission profile") {
		t.Fatalf("restriction = %v", err)
	}
}

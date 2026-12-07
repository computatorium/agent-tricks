package host

import (
	"bytes"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexInvocation(t *testing.T) {
	prompt := "--dangerously-bypass-approvals-and-sandbox\n$(touch unexpected) 'quoted'"
	request := Request{
		Host: "codex", Prompt: prompt, Dir: filepath.Join("project with spaces", "worktree"),
		Provider: "openai", Model: "team/Model.v2:Canary", Effort: "xhigh", ReadOnly: true,
	}
	invocation, err := codexAdapter().build(request)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--color", "never",
		"--sandbox", "read-only", "-c", `approval_policy="never"`, "-c", `model_provider="openai"`,
		"-c", "agents.enabled=false",
		"-c", "memories.use_memories=false", "-c", "memories.generate_memories=false",
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "skill_mcp_dependency_install",
		"-c", `web_search="disabled"`,
		"--model=team/Model.v2:Canary", "-c", `model_reasoning_effort="xhigh"`, "-",
	}
	if !slices.Equal(invocation.Args, want) || invocation.Stdin != prompt || invocation.Decode == nil {
		t.Fatalf("invocation = %#v, want arguments %q and prompt on stdin", invocation, want)
	}

	invocation, err = codexAdapter().build(Request{Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	want = []string{
		"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--color", "never",
		"--sandbox", "workspace-write", "-c", `approval_policy="never"`, "-c", `model_provider="openai"`,
		"-c", "agents.enabled=false",
		"-c", "memories.use_memories=false", "-c", "memories.generate_memories=false",
		"--disable", "hooks", "--disable", "apps", "--disable", "plugins", "--disable", "skill_mcp_dependency_install", "-",
	}
	if !slices.Equal(invocation.Args, want) || invocation.Stdin != prompt {
		t.Fatalf("default invocation = %#v, want arguments %q and prompt on stdin", invocation, want)
	}
}

func TestRunCodexDisablesConfiguredMCPServers(t *testing.T) {
	installFakeCodex(t, `overridden=false
for arg in "$@"; do
    if [ "$arg" = "$AX_TEST_CODEX_MCP_OVERRIDE" ]; then overridden=true; fi
done
if [ "$1" = mcp ]; then
    if $overridden && [ -z "$AX_TEST_CODEX_MCP_REQUIRED" ]; then
        printf '%s\n' '[{"name":"repo.tool\"name","enabled":false}]'
    else
        printf '%s\n' '[{"name":"repo.tool\"name","enabled":true}]'
    fi
    exit 0
fi
if ! $overridden; then exit 17; fi
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"isolated"}}' '{"type":"turn.completed"}'`)
	t.Setenv("AX_TEST_CODEX_MCP_OVERRIDE", `mcp_servers={"repo.tool\"name"={enabled=false}}`)
	t.Setenv("AX_TEST_CODEX_MCP_REQUIRED", "")
	var output bytes.Buffer
	request := Request{Host: "codex", Dir: t.TempDir(), Prompt: "read a file", ReadOnly: true}
	if err := Run(t.Context(), request, &output, io.Discard); err != nil || output.String() != "isolated\n" {
		t.Fatalf("output %q, error %v", &output, err)
	}
	t.Setenv("AX_TEST_CODEX_MCP_REQUIRED", "yes")
	output.Reset()
	if err := Run(t.Context(), request, &output, io.Discard); err == nil || !strings.Contains(err.Error(), "left enabled servers") || output.Len() != 0 {
		t.Fatalf("required server: output %q, error %v", &output, err)
	}
}

func TestRunCodexRestrictsLaunchAfterEmptyMCPInventory(t *testing.T) {
	installFakeCodex(t, `if [ "$1" = mcp ]; then
    printf '[]\n'
    printf enabled > changed-config
    exit 0
fi
[ -f changed-config ] || exit 15
ignored=false
no_root_markers=false
untrusted=false
for arg in "$@"; do
    case "$arg" in
        --ignore-user-config) ignored=true ;;
        'project_root_markers=[]') no_root_markers=true ;;
        projects=*'trust_level="untrusted"'*) untrusted=true ;;
    esac
done
$ignored && $no_root_markers && $untrusted || exit 17
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"isolated"}}' '{"type":"turn.completed"}'`)
	request := Request{Host: "codex", Dir: t.TempDir(), Prompt: "read a file", ReadOnly: true}
	var output bytes.Buffer
	starts := 0
	request.OnStart = func() { starts++ }
	if err := Run(t.Context(), request, &output, io.Discard); err != nil || output.String() != "isolated\n" || starts != 1 {
		t.Fatalf("output %q, starts %d, error %v", &output, starts, err)
	}
}

func TestDecodeCodexOutput(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"example"}
{"type":"item.completed","item":{"id":"item_0","type":"error","message":"configuration warning"}}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"I will run a check."}}
{"type":"item.completed","item":{"id":"item_2","type":"command_execution","aggregated_output":"check output"}}
{"type":"item.completed","item":{"id":"item_3","type":"agent_message","text":"AX_CODEX_JSON_OK"}}
{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":5,"output_tokens":8,"reasoning_output_tokens":3}}`
	var output bytes.Buffer
	var usage Usage
	invocation, err := codexInvocation(Request{Model: "gpt-6-luna", Effort: "low",
		OnUsage: func(value Usage) { usage = value }})
	if err != nil {
		t.Fatal(err)
	}
	if err := invocation.Decode(strings.NewReader(stream), &output); err != nil {
		t.Fatal(err)
	}
	if want := "AX_CODEX_JSON_OK\n"; output.String() != want {
		t.Errorf("output = %q, want %q", output.String(), want)
	}
	if usage.ModelCalls != nil || usage.ModelID != "" || usage.Effort != "" ||
		usage.InputTokens == nil || *usage.InputTokens != 10 || usage.OutputTokens == nil || *usage.OutputTokens != 8 {
		t.Errorf("usage = %+v, want 10 input and 8 output tokens with unknown model, effort, and calls", usage)
	}
}

func TestDecodeCodexOutputRejectsUnverifiedTurns(t *testing.T) {
	const response = `{"type":"item.completed","item":{"type":"agent_message","text":"unverified"}}` + "\n"
	const completed = `{"type":"turn.completed","usage":{}}` + "\n"
	tests := []struct {
		name, stream, want string
	}{
		{"truncated", response, "without a completed turn"},
		{"missing text", completed, "no final agent message"},
		{"late text", `{"type":"turn.started"}` + "\n" + completed + response, "after turn completion"},
		{"rejected", response + `{"type":"turn.failed","error":{"message":"model unavailable"}}`, "model unavailable"},
		{"error event", response + `{"type":"error","message":"account unavailable"}`, "account unavailable"},
		{"rerouted", response + `{"type":"item.completed","item":{"type":"error","message":"model rerouted: modelA -> modelB"}}` + "\n" + completed, "model rerouted"},
		{"malformed", response + completed + "{", "decode Codex event"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			err := decodeCodexOutput(strings.NewReader(test.stream), &output, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) || output.Len() != 0 {
				t.Errorf("output = %q, error = %v, want empty output and %q", output.String(), err, test.want)
			}
		})
	}
}

func TestCodexRejectsUnsupportedOverrides(t *testing.T) {
	tests := []struct {
		request Request
		want    string
	}{
		{Request{Prompt: "task", Provider: "anthropic"}, `provider "anthropic"`},
		{Request{Prompt: "task", Effort: `high"; model="other`}, `unknown Codex reasoning effort`},
		{Request{Prompt: "task", Effort: "high"}, `select an exact model ID`},
	}
	for _, test := range tests {
		_, err := codexAdapter().build(test.request)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("build(%+v) error = %v, want %q", test.request, err, test.want)
		}
	}
}

func TestCheckCodexModel(t *testing.T) {
	const catalog = `{"models":[
		{"slug":"team/Model.v2:Canary","supported_reasoning_levels":[{"effort":"low"},{"effort":"xhigh"}]}
	]}`
	if err := checkCodexModel(strings.NewReader(catalog), Request{Model: "team/Model.v2:Canary", Effort: "xhigh"}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		request Request
		want    string
	}{
		{Request{Model: "team/model.v2:canary"}, `no exact model ID`},
		{Request{Model: "team/Model.v2:Canary", Effort: "ultra"}, `available: low, xhigh`},
	}
	for _, test := range tests {
		err := checkCodexModel(strings.NewReader(catalog), test.request)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("checkCodexModel(%+v) error = %v, want %q", test.request, err, test.want)
		}
	}
}

func TestCodexSkillDirectory(t *testing.T) {
	home := t.TempDir()
	custom := t.TempDir()
	t.Setenv("CODEX_HOME", custom)
	adapter := codexAdapter()
	want := filepath.Join(home, ".codex", "skills")
	if got := adapter.skillDir(home); got != want {
		t.Errorf("skillDir(%q) = %q, want %q", home, got, want)
	}
	want = filepath.Join(custom, "skills")
	if got := adapter.envSkillDir(); got != want {
		t.Errorf("envSkillDir() = %q, want %q", got, want)
	}
	if !strings.Contains(adapter.SkillCommand, "/skills") || !strings.Contains(adapter.SkillCommand, "$ax") {
		t.Errorf("SkillCommand = %q, want Codex skill picker and direct mention", adapter.SkillCommand)
	}
}

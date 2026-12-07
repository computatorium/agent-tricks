package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestAGYInvocationKeepsLiteralPromptAndRestrictions(t *testing.T) {
	home := t.TempDir()
	homeVar := "HOME"
	if runtime.GOOS == "windows" {
		homeVar = "USERPROFILE"
	}
	t.Setenv(homeVar, home)
	dir := agyConfigDir(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	existing := `{"toolPermission":"strict","permissions":{"ask":["read_file(ask.txt)"],"deny":["read_file(private.txt)"],"allow":["write_file(*)"]}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}

	req := Request{
		Host: "agy", Provider: "google", Model: "gemini-3.8-flash-low",
		Effort: "low", ReadOnly: true, Prompt: "/literal\n$(echo 'quoted'); --continue",
	}
	inv, err := Prepare(req)
	if err != nil {
		t.Fatal(err)
	}
	var prompt agyPrompt
	if err := json.Unmarshal([]byte(inv.Stdin), &prompt); err != nil {
		t.Fatal(err)
	}
	if prompt.Event != "user" || prompt.Message.Content != req.Prompt || slices.Contains(inv.Args, "--continue") {
		t.Fatalf("invalid prompt transport: %q %q", inv.Args, inv.Stdin)
	}
	if !slices.Contains(inv.Args, "--disable-slash-commands") || !slices.Contains(inv.Args, "--sandbox") {
		t.Fatalf("missing restrictions: %v", inv.Args)
	}
	var settings agySettings
	if err := json.Unmarshal([]byte(inv.Args[slices.Index(inv.Args, "--settings")+1]), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.ToolPermission != "strict" || settings.AllowNonWorkspaceAccess || len(settings.Permissions.Allow) != 0 ||
		!reflect.DeepEqual(settings.Permissions.Ask, []string{"read_file(ask.txt)"}) {
		t.Fatalf("unexpected session settings: %+v", settings)
	}
	for _, rule := range []string{"read_file(private.txt)", "write_file(*)", "command(*)", "read_url(*)", "execute_url(*)", "download_url(*)", "mcp(*)"} {
		if !slices.Contains(settings.Permissions.Deny, rule) {
			t.Errorf("missing deny rule %q", rule)
		}
	}
	req.ReadOnly = false
	if _, err := Prepare(req); err == nil {
		t.Fatal("accepted a writable request")
	}
}

func TestAGYPreflightMetadata(t *testing.T) {
	model := []byte(`{"status":"SUCCESS","command":{"name":"model","data":{"id":"gemini-3.8-flash-low","effort":"low"}}}`)
	for _, tc := range []struct {
		model, effort string
		wantError     bool
	}{
		{"gemini-3.8-flash-low", "low", false},
		{"gemini-3.8-flash-low", "high", true},
		{"gemini-3.8-flash", "low", true},
	} {
		err := checkAGYSelection(model, Request{Model: tc.model, Effort: tc.effort})
		if (err != nil) != tc.wantError {
			t.Errorf("selection %q at %q: %v", tc.model, tc.effort, err)
		}
	}
	for _, tc := range []struct {
		name, data string
		wantError  bool
	}{
		{"none", `{"hooks":[]}`, false},
		{"disabled", `{"hooks":[{"name":"example","enabled":false}]}`, false},
		{"active", `{"hooks":[{"name":"example","enabled":true}]}`, true},
		{"ambiguous", `{"hooks":[{"name":"example"}]}`, true},
		{"missing", `{}`, true},
	} {
		data := `{"status":"SUCCESS","command":{"name":"hooks","data":` + tc.data + `}}`
		if err := checkAGYHooks([]byte(data)); (err != nil) != tc.wantError {
			t.Errorf("hooks %s: %v", tc.name, err)
		}
	}
}

func TestAGYOutputRequiresFreshSuccessfulTurn(t *testing.T) {
	const init = `{"event":"init","conversation_id":"c1","init":{"model":"gemini-3.8-flash-low","permission_mode":"request-review"}}` + "\n"
	const step = `{"event":"step_update","step_update":{"text_delta":"partial","usage":{"input_tokens":1000,"output_tokens":999}}}` + "\n"
	const result = `{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"final\n","num_turns":1,"usage":{"input_tokens":25,"output_tokens":16,"thinking_tokens":12,"cache_read_tokens":17}}}` + "\n"
	for _, test := range []struct {
		name, stream string
		want         string
	}{
		{name: "completed", stream: init + step + result, want: "final\n"},
		{name: "unfinished", stream: init + step},
		{name: "waiting", stream: init + strings.Replace(result, "SUCCESS", "WAITING", 1)},
		{name: "terminal error", stream: init + strings.Replace(result, `"status":"SUCCESS"`, `"status":"SUCCESS","error":"failed"`, 1)},
		{name: "wrong model", stream: strings.Replace(init, "flash-low", "flash-high", 1) + result},
		{name: "wrong permission", stream: strings.Replace(init, "request-review", "always-proceed", 1) + result},
		{name: "wrong session", stream: init + strings.Replace(result, "c1", "c2", 1)},
		{name: "resumed", stream: init + strings.Replace(result, `"num_turns":1`, `"num_turns":2`, 1)},
		{name: "malformed", stream: init + result[:len(result)-3]},
		{name: "duplicate result", stream: init + result + result},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output strings.Builder
			var receipts []Usage
			req := Request{
				Model:   "gemini-3.8-flash-low",
				Effort:  "low",
				OnUsage: func(usage Usage) { receipts = append(receipts, usage) },
			}
			err := decodeAGYOutput(strings.NewReader(test.stream), &output, req, "request-review")
			if test.want == "" {
				if err == nil || output.Len() != 0 || len(receipts) != 0 {
					t.Fatalf("accepted invalid response %q (%v), usage %+v", output.String(), err, receipts)
				}
				return
			}
			if err != nil || output.String() != test.want {
				t.Fatalf("output = %q, err = %v", output.String(), err)
			}
			if len(receipts) != 1 || receipts[0].ModelCalls != nil ||
				receipts[0].ModelID != req.Model || receipts[0].Effort != "" ||
				receipts[0].InputTokens == nil || *receipts[0].InputTokens != 25 ||
				receipts[0].OutputTokens == nil || *receipts[0].OutputTokens != 16 {
				t.Fatalf("usage receipt = %+v", receipts)
			}
		})
	}
}

func TestAGYFindsManagedLegacySkillPastEmptyCurrentDir(t *testing.T) {
	isolateIntegrationCache(t)
	home := t.TempDir()
	current := filepath.Join(home, ".gemini", "config", "skills")
	legacy := filepath.Join(agyConfigDir(home), "skills")
	seedLegacyAGY(t, home, legacy)
	if err := os.MkdirAll(filepath.Join(current, "ax"), 0700); err != nil {
		t.Fatal(err)
	}
	if actual := agySkillDir(home); actual != legacy {
		t.Fatalf("skill directory = %s, want %s", actual, legacy)
	}
	paths, err := Remove("agy", home)
	if err != nil || len(paths) != 2 {
		t.Fatalf("remove legacy integration = %v, %v", paths, err)
	}
	for _, path := range []string{
		filepath.Join(legacy, "ax", "SKILL.md"),
		filepath.Join(home, ".gemini", "config", "agents", agyReviewerName+".md"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("legacy artifact remains at %s: %v", path, err)
		}
	}
	paths, err = Install("agy", home)
	if err != nil || len(paths) != 2 {
		t.Fatalf("install integration at current location = %v, %v", paths, err)
	}
	if _, err := os.Stat(filepath.Join(current, "ax", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

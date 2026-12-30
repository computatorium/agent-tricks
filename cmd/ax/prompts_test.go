package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agenttricks/internal/core"
)

func TestPromptCustomizationReachesExportsAndWorkerBriefs(t *testing.T) {
	isolate(t)
	project := t.TempDir()
	call := func(command string, args ...string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		argv := append([]string{command, "--project", project, "--host", "pi"}, args...)
		if err := runCLI(t.Context(), argv, &out, &diagnostics); err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		return out.String()
	}
	const custom = "Check each fixture.\nKeep `--literal` and $HOME."
	call("prompt", "set", "role.reviewer", "--", custom)
	call("prompt", "set", "language.go", "--", "Check Go examples.")
	call("prompt", "set", "workflow.review", "--", "Use the issue as the spec.")
	if list := call("prompt", "list"); !strings.Contains(list, "role.reviewer") {
		t.Fatal(list)
	}
	if show := call("prompt", "show", "role.reviewer"); !strings.Contains(show, custom) || !strings.Contains(show, "role.reviewer.md") {
		t.Fatal(show)
	}
	if diff := call("prompt", "diff", "role.reviewer"); !strings.Contains(diff, "+Check each fixture.") {
		t.Fatal(diff)
	}
	args := []string{".x2", "review", "--lang", "go"}
	export := call("expand", args...)
	var plan core.Plan
	if err := json.Unmarshal([]byte(call("plan", append(args, "--json")...)), &plan); err != nil {
		t.Fatal(err)
	}
	brief, err := core.WorkerPrompt(plan, plan.Nodes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{custom, "Use the issue as the spec.", "Check Go examples.", "fresh, read-only"} {
		if !strings.Contains(export, want) || !strings.Contains(brief, want) {
			t.Fatalf("missing %q in exported or worker prompt", want)
		}
	}
	if _, ok := plan.Prompts["role.builder"]; ok {
		t.Fatal("unrelated builder direction in plan receipt")
	}
	call("prompt", "reset", "role.reviewer")
	if strings.Contains(call("expand", args...), custom) {
		t.Fatal("new export kept reset prompt")
	}
	brief, err = core.WorkerPrompt(plan, plan.Nodes[0].ID)
	if err != nil || !strings.Contains(brief, custom) {
		t.Fatal("previous plan changed after reset", err)
	}
}

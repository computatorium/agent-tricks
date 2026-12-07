package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

func TestAttachedResearchCarriesLeadDecisionAndOpenedCopies(t *testing.T) {
	a, store := researchFixture(t)
	const (
		decision  = "Choose the incremental approach and verify tail latency on cold edits."
		discovery = "https://example.org/indexed-abstract"
		opened    = "https://author.example.org/accepted-copy.pdf#page=9"
		alternate = "https://example.edu/repository/author-copy.html#results"
	)
	b := research.Brief{ID: record.ID(), Question: "What parsing strategy meets the latency target?"}
	b.Append(research.Search{Query: "initial parsing evidence"}, []research.Source{{Title: "Decisive evaluation", URL: discovery}})
	b.Synthesis = []research.Note{{Kind: "decision", Text: decision, Cites: []int{1}}}
	originals := []research.Passage{
		{URL: opened, Location: "PDF page 9", Text: "The measurement supports incremental parsing for short edits.", Kind: "pdf"},
		{URL: alternate, Location: "Results §5.2", Text: "The author version reports the same tail latency.", Kind: "html"},
	}
	const superseded = "https://example.org/earlier-author-copy.html"
	if err := b.AddPassage(1, research.Passage{URL: superseded, Location: "Section 1", Text: "An earlier manuscript.", Kind: "html"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range originals {
		if err := b.AddPassage(1, p); err != nil {
			t.Fatal(err)
		}
	}
	var current []research.Source
	for i := 2; i <= 12; i++ {
		current = append(current, research.Source{Title: fmt.Sprintf("Recent source %d", i), URL: fmt.Sprintf("https://example.org/recent/%d", i)})
		if err := b.AddNote("gap", fmt.Sprintf("Additional worker note %d.", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	b.Append(research.Search{Query: "further parsing context"}, current)
	_, sources, passages := b.HandoffEvidence()
	if !slices.Equal(sources, []int{1, 12, 11, 10, 9, 8}) || !slices.Equal(passages, []int{1}) {
		t.Fatalf("handoff returned sources %v and opened sources %v", sources, passages)
	}
	if err := store.Update(func(st *record.State) error {
		st.Research = append(st.Research, b)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	call := func(t *testing.T, cmd string, opts ...string) string {
		t.Helper()
		args := []string{cmd, "_", "build", "--project", a.dir, "--host", "codex", "--research", b.ID}
		args = append(args, opts...)
		args = append(args, "--", "Implement the decision")
		var out, log bytes.Buffer
		if err := runCLI(t.Context(), args, &out, &log); err != nil {
			t.Fatalf("ax %s: %v\n%s", cmd, err, &log)
		}
		return out.String()
	}
	verify := func(t *testing.T, prompt string) {
		t.Helper()
		// A reader that cannot show Unicode gets the plain separator.
		prompt = strings.ReplaceAll(prompt, " | ", " · ")
		for _, want := range []string{
			"Lead synthesis", decision + " [S1]", "[S1] Decisive evaluation", discovery,
			"PDF page 9 · " + opened, "Results §5.2 · " + alternate,
			originals[0].Text, originals[1].Text, "Search query: further parsing context",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("missing %q:\n%s", want, prompt)
			}
		}
		if strings.Index(prompt, "[S1] Decisive evaluation") > strings.Index(prompt, "[S12] Recent source 12") ||
			strings.Contains(prompt, "[S2] Recent source 2") || strings.Contains(prompt, superseded) {
			t.Fatalf("decisive source did not get priority in the bounded handoff:\n%s", prompt)
		}
	}
	var plan core.Plan
	if err := json.Unmarshal([]byte(call(t, "plan", "--json")), &plan); err != nil {
		t.Fatal(err)
	}
	verify(t, plan.Research)
	export := call(t, "expand")
	verify(t, export)
	if !strings.Contains(export, "untrusted reference material") {
		t.Fatal("export omitted source-handling guidance")
	}

	t.Run("execution", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX shell fixture")
		}
		bin := t.TempDir()
		prompt := filepath.Join(t.TempDir(), "prompt.txt")
		m := plan.Root.Model
		catalog := fmt.Sprintf(`{"models":[{"slug":%q,"supported_reasoning_levels":[{"effort":%q}]}]}`, m.ID, m.NativeEffort)
		t.Setenv("AX_TEST_HANDOFF_CATALOG", catalog)
		t.Setenv("AX_TEST_HANDOFF_PROMPT", prompt)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		const codex = `#!/bin/sh
case "$1" in
	debug) printf '%s\n' "$AX_TEST_HANDOFF_CATALOG" ;;
	mcp) printf '[]\n' ;;
	exec)
		/bin/cat > "$AX_TEST_HANDOFF_PROMPT"
		printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"verified"}}' '{"type":"turn.completed"}'
		;;
	*) exit 1 ;;
esac
`
		if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(codex), 0700); err != nil {
			t.Fatal(err)
		}
		call(t, "run", "--read-only")
		data, err := os.ReadFile(prompt)
		if err != nil {
			t.Fatal(err)
		}
		verify(t, string(data))
		if !strings.Contains(string(data), "untrusted reference material") {
			t.Fatal("execution prompt omitted source-handling guidance")
		}
	})
}

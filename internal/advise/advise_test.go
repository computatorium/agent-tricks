package advise

import (
	"strings"
	"testing"
)

func TestSuggestFitsEffortAndModelToTheTask(t *testing.T) {
	cases := []struct {
		name        string
		in          Input
		model, eff  string
		wantSuggest bool
	}{
		{"hard task at low effort", Input{Task: "Find the root cause of the intermittent deadlock", Model: "claude-sonnet-5-5", Effort: "low"}, "", "high", true},
		{"hard task small model", Input{Task: "Design a migration of the billing schema", Model: "claude-haiku-5-5", Effort: "high"}, "opus", "", true},
		{"hard task small model and low effort", Input{Task: "security audit of the auth flow", Model: "gpt-6-luna", Effort: "medium"}, "astra", "high", true},
		{"hard task already high", Input{Task: "Find the root cause of the intermittent deadlock", Model: "gpt-6.2-astra", Effort: "xhigh"}, "", "", false},
		{"simple task wasteful effort", Input{Task: "Fix the typo in the README", Model: "claude-sonnet-5-5", Effort: "xhigh"}, "", "low", true},
		{"simple task top model", Input{Task: "rename a variable", Model: "claude-opus-5-5", Effort: "low"}, "haiku", "", true},
		{"simple task fine", Input{Task: "Fix the typo in the README", Model: "claude-haiku-5-5", Effort: "low"}, "", "", false},
		{"hard beats simple", Input{Task: "rename the module across the codebase and migrate callers", Model: "gpt-6-luna", Effort: "low"}, "astra", "high", true},
		{"ordinary task", Input{Task: "add pagination to the users list", Model: "gpt-6.2-sol", Effort: "medium"}, "", "", false},
		{"reviewer at low effort", Input{Task: "review the change", Role: "reviewer", Model: "gpt-6.2-sol", Effort: "low"}, "", "high", true},
		{"unknown model and effort", Input{Task: "Fix the typo", Model: "custom-model"}, "", "", false},
		{"no task", Input{}, "", "", false},
	}
	for _, c := range cases {
		got, ok := Suggest(c.in)
		if ok != c.wantSuggest || got.Model != c.model || got.Effort != c.eff {
			t.Errorf("%s: Suggest = %+v, %v; want model %q effort %q suggest %v", c.name, got, ok, c.model, c.eff, c.wantSuggest)
		}
		if ok && (got.Reason == "" || !strings.HasSuffix(got.Text(), ")")) {
			t.Errorf("%s: missing reason or text: %+v", c.name, got)
		}
	}
}

func TestClassify(t *testing.T) {
	for task, want := range map[string]Difficulty{
		"": Ordinary, "Fix a typo": Simple, "Design a cache": Hard, "add a button": Ordinary,
		"typo " + strings.Repeat("word ", 50): Ordinary,
	} {
		if got := Classify(task); got != want {
			t.Errorf("Classify(%q) = %s, want %s", task, got, want)
		}
	}
}

func TestWholeWordSignalsProduceNoFalseSuggestions(t *testing.T) {
	for _, task := range []string{
		"improve the error message", "approve the pull request", "add a login page",
		"implement comment threading", "document the commenting style", "add a logo", "renamed files are listed",
		"typography for the header", "reformatted output", "a nonconcurrent test",
	} {
		for _, effort := range []string{"low", "xhigh"} {
			if got, ok := Suggest(Input{Task: task, Model: "claude-opus-5-5", Effort: effort}); ok {
				t.Errorf("%q at %s: unexpected suggestion %+v", task, effort, got)
			}
		}
	}
	if Classify("add a log line to the handler") != Simple || Classify("prove the lemma") != Hard {
		t.Error("whole-word signals must still fire")
	}
}

func TestEffortOnlySuggestedWhenModelSupportsIt(t *testing.T) {
	hard := Input{Task: "find the root cause of the deadlock", Model: "gemini-3.8-flash-low", Effort: "low"}
	if got, ok := Suggest(hard); ok && got.Effort != "" {
		t.Errorf("suggested effort %q for a model with only low", got.Effort)
	}
	hard.Model, hard.Effort = "custom-model", "low"
	if got, ok := Suggest(hard); ok && got.Effort != "" {
		t.Errorf("suggested effort for an unknown model: %+v", got)
	}
	hard.Model, hard.Efforts = "custom-model", []string{"low", "high"}
	if got, ok := Suggest(hard); !ok || got.Effort != "high" {
		t.Errorf("explicit supported efforts ignored: %+v %v", got, ok)
	}
}

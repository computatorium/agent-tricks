package settings

import (
	"reflect"
	"slices"
	"testing"
)

func TestDefaultAndLayeredRoles(t *testing.T) {
	cfg := Default()
	if cfg.Profile != "daily" || cfg.Harness != "codex" || cfg.Provider != "openai" ||
		cfg.MaxParallel != 4 || cfg.Repairs != 1 || cfg.CountMode != "each" || cfg.Headcount != nil {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Abbreviations["p"] != "plan" || cfg.Abbreviations["x"] != "expand" || cfg.Abbreviations["r"] != "run" {
		t.Fatalf("unexpected abbreviations: %v", cfg.Abbreviations)
	}
	for _, setting := range [][3]string{
		{"role.builder.model", "openai/earlier", "user"},
		{"model", "openai/repo", "repo"},
		{"effort", "medium", "repo"},
		{"role.reviewer.model", "openai/Review-Snapshot", "invocation"},
		{"role.reviewer.effort", "HIGH", "invocation"},
		{"phases", "review, repair integration", "invocation"},
	} {
		if err := cfg.Set(setting[0], setting[1], setting[2]); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range roleNames {
		want, source := Role{Model: "openai/repo", Effort: "medium"}, "repo"
		if name == "reviewer" {
			want, source = Role{Model: "openai/Review-Snapshot", Effort: "high"}, "invocation"
		}
		if cfg.Roles[name] != want || cfg.Sources["role."+name+".model"] != source || cfg.Sources["role."+name+".effort"] != source {
			t.Errorf("%s has %+v, want %+v from %s", name, cfg.Roles[name], want, source)
		}
	}
	if !slices.Equal(cfg.Phases, []string{"review", "fix", "integrate"}) {
		t.Fatalf("unexpected phases: %v", cfg.Phases)
	}
	if err := cfg.Set("phases", `["review", "integrate"]`, "repo"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Phases, []string{"review", "integrate"}) || cfg.Sources["phases"] != "repo" {
		t.Fatalf("unexpected array phases: %v (%s)", cfg.Phases, cfg.Sources["phases"])
	}
}

func TestFeatureGroupsAndNamedSettings(t *testing.T) {
	cfg := Default()
	for _, setting := range [][2]string{
		{"feature.review", "off"},
		{"feature.review.external", "on"},
		{"feature.review.internal", "off"},
		{"alias.quick", "openai/gpt-6-luna"},
		{"route.local", "http://localhost:1234"},
		{"abbreviation.rp", "review --mode constructive"},
	} {
		if err := cfg.Set(setting[0], setting[1], "repo"); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.Enabled("review.external") || cfg.Enabled("review.internal.verbose") || !cfg.Enabled("reviewers") {
		t.Fatalf("unexpected group behavior: %v", cfg.Features)
	}
	if err := cfg.Set("feature.review", "true", "invocation"); err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled("review.external") || cfg.Enabled("review.internal.verbose") {
		t.Fatalf("lost child settings when enabling group: %v", cfg.Features)
	}
	if cfg.Aliases["quick"] != "openai/gpt-6-luna" || cfg.Routes["local"] != "http://localhost:1234" ||
		cfg.Abbreviations["rp"] != "review --mode constructive" || cfg.Sources["abbreviation.rp"] != "repo" {
		t.Fatalf("unexpected named settings: %+v", cfg)
	}
}

func TestHarnessDefaultsPreserveExplicitSettings(t *testing.T) {
	cfg := Default()
	if err := cfg.Set("harness", "AGY", "repo"); err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "google" || cfg.Roles["reviewer"].Model != "google/gemini-3.8-flash-high" ||
		cfg.Roles["builder"].Model != "google/gemini-3.8-flash-medium" || cfg.Sources["harness"] != "repo" ||
		cfg.Sources["role.builder.model"] != "built-in: agy" || cfg.Sources["provider"] != "built-in: agy" {
		t.Fatalf("unexpected AGY defaults: %+v", cfg)
	}
	for _, setting := range [][2]string{
		{"role.reviewer.model", "google/gemini-3.8-flash-high"},
		{"effort", "low"},
	} {
		if err := cfg.Set(setting[0], setting[1], "invocation"); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.Roles["builder"].Model != "google/gemini-3.8-flash-low" ||
		cfg.Roles["reviewer"].Model != "google/gemini-3.8-flash-high" {
		t.Fatalf("unexpected AGY tier selection: %+v", cfg.Roles)
	}
	if err := cfg.UseHarness("claude"); err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "anthropic" || cfg.Roles["builder"] != (Role{Model: "anthropic/sonnet", Effort: "low"}) ||
		cfg.Roles["orchestrator"].Model != "anthropic/opus" || cfg.Roles["reviewer"].Model != "google/gemini-3.8-flash-high" {
		t.Fatalf("unexpected Claude defaults: %+v", cfg)
	}
	if err := cfg.Set("provider", "openai", "repo"); err != nil {
		t.Fatal(err)
	}
	if cfg.Roles["builder"].Model != "" || cfg.Roles["reviewer"].Model != "google/gemini-3.8-flash-high" {
		t.Fatalf("unexpected roles after changing provider: %+v", cfg.Roles)
	}
	if err := cfg.UseHarness("pi"); err != nil {
		t.Fatal(err)
	}
	if cfg.Roles["builder"].Model != "openai/gpt-6-luna" || cfg.Sources["provider"] != "repo" {
		t.Fatalf("unexpected Pi defaults: %+v", cfg)
	}
	if err := cfg.UseHarness("another-harness"); err != nil {
		t.Fatal(err)
	}
	if cfg.Harness != "another-harness" || cfg.Roles["builder"].Model != "" {
		t.Fatalf("unexpected custom harness defaults: %+v", cfg)
	}
}

func TestInvalidSettingsKeepEffectiveValues(t *testing.T) {
	cfg := Default()
	for _, setting := range [][2]string{
		{"max_parallel", "0"}, {"repairs", "-1"}, {"agents", "-3"}, {"counts", "some"},
		{"provider", ""}, {"preview", "maybe"}, {"phases", "review, unknown"},
		{"phases", `["review,fix"]`}, {"phases", `["review", 5]`},
		{"role.unknown.effort", "medium"}, {"role.builder.effort", "extra"}, {"model", ""},
		{"harness", "two words"}, {"feature.plan..json", "off"}, {"unknown", "true"},
	} {
		if err := cfg.Set(setting[0], setting[1], "invocation"); err == nil {
			t.Errorf("Set(%q, %q) accepted an invalid setting", setting[0], setting[1])
		}
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Fatalf("invalid settings changed the defaults: %+v", cfg)
	}
}

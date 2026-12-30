package catalog

import (
	"strings"
	"testing"
	"time"
)

func TestRegistryDrivesDefaultPlansAndMatrix(t *testing.T) {
	if err := catalogData().err; err != nil {
		t.Fatal(err)
	}
	for _, p := range catalogData().Providers {
		for _, role := range roles {
			s, err := Resolve(role, Options{Provider: p.ID, Preview: true})
			if err != nil {
				t.Fatalf("%s %s: %v", p.ID, role, err)
			}
			if s.Requested != p.Defaults[role]+"@latest" || s.Provider != p.ID || s.Route != p.ID || (s.NativeEffort == "") != (p.ID == "cursor") {
				t.Fatalf("%s %s: unexpected selection %+v", p.ID, role, s)
			}
			if !strings.Contains(Matrix(true, nil), s.ID) || !strings.Contains(MatrixMarkdown(true, nil), p.Docs) {
				t.Fatalf("matrix missing %s or its documentation link", s.ID)
			}
		}
	}
}

func TestModelRoutesAndEffort(t *testing.T) {
	configured := map[string]string{"anthropic": "enabled", "lab": "enabled", "openrouter": "enabled", "azure": "eastus"}
	tests := []struct {
		name, role                        string
		options                           Options
		id, provider, route, effort, want string
	}{
		{name: "cursor native selector", role: "reviewer", options: Options{Provider: "cursor", Model: "sonnet-5.5-thinking"}, id: "sonnet-5.5-thinking", provider: "cursor", route: "cursor"},
		{name: "frontier", role: "orchestrator", id: "gpt-6.2-astra", provider: "openai", route: "openai", effort: "high"},
		{name: "budget builder", role: "builder", options: Options{Model: "luna", Effort: "xhigh"}, id: "gpt-6-luna", provider: "openai", route: "openai", effort: "xhigh"},
		{name: "reviewer independent", role: "reviewer", id: "gpt-6.2-sol", provider: "openai", route: "openai", effort: "high"},
		{name: "opus upgrade", role: "builder", options: Options{Model: "opus", Routes: map[string]string{"anthropic": "enabled"}}, id: "claude-opus-5-5", provider: "anthropic", route: "anthropic", effort: "medium"},
		{name: "sonnet review", role: "reviewer", options: Options{Model: "sonnet", Routes: map[string]string{"anthropic": "enabled"}}, id: "claude-sonnet-5-5", provider: "anthropic", route: "anthropic", effort: "high"},
		{name: "mixed route required", role: "builder", options: Options{Model: "opus"}, want: "route \"anthropic\" is not configured"},
		{name: "router upstream bare ID", role: "orchestrator", options: Options{Provider: "openrouter", Model: "gpt-6.2-astra", Routes: configured}, id: "openai/gpt-6.2-astra", provider: "openai", route: "openrouter", effort: "high"},
		{name: "router anthropic", role: "reviewer", options: Options{Provider: "openrouter", Model: "openrouter/anthropic/claude-sonnet-5.5", Routes: configured}, id: "anthropic/claude-sonnet-5.5", provider: "anthropic", route: "openrouter", effort: "high"},
		{name: "new model alias", role: "builder", options: Options{Model: "fastfix", Aliases: map[string]string{"fastfix": "lab/Team/code.v2:FP16"}, Routes: configured}, id: "Team/code.v2:FP16", provider: "lab", route: "lab"},
		{name: "managed deployment", role: "builder", options: Options{Model: "Deployments/Prod-East", Provider: "azure", Routes: configured}, want: "route \"deployments\" is not configured"},
		{name: "qualified managed deployment", role: "builder", options: Options{Model: "azure/Deployments/Prod-East", Provider: "azure", Routes: configured}, id: "Deployments/Prod-East", provider: "azure", route: "azure"},
		{name: "unbound managed role", role: "reviewer", options: Options{Provider: "azure", Routes: configured}, want: "no model binding"},
		{name: "explicit effort unknown", role: "builder", options: Options{Provider: "lab", Model: "code", Effort: "xhigh", Routes: configured}, want: "no known portable effort"},
		{name: "explicit effort unsupported", role: "builder", options: Options{Provider: "google", Model: "argon", Effort: "xhigh"}, want: "supports only low, medium, high"},
		{name: "typo", role: "builder", options: Options{Model: "astr"}, want: "openai/gpt-6.2-astra"},
		{name: "ambiguous", role: "builder", options: Options{Model: "flash"}, want: "ambiguous model"},
		{name: "alias cycle", role: "builder", options: Options{Model: "a", Aliases: map[string]string{"a": "b", "b": "a"}}, want: "cycle"},
		{name: "default preview guard", role: "orchestrator", options: Options{Provider: "mistral"}, want: "preview"},
		{name: "exact preview guard", role: "orchestrator", options: Options{Provider: "mistral", Model: "mistral/mistral-large-4"}, want: "preview"},
		{name: "explicit preview", role: "orchestrator", options: Options{Provider: "mistral", Model: "mistral/mistral-large-4", Preview: true}, id: "mistral-large-4", provider: "mistral", route: "mistral", effort: "high"},
		{name: "Claude native alias", role: "reviewer", options: Options{Provider: "anthropic", Model: "anthropic/sonnet", Effort: "xhigh"}, id: "sonnet", provider: "anthropic", route: "anthropic", effort: "xhigh"},
		{name: "AGY suffix", role: "builder", options: Options{Provider: "google", Model: "google/gemini-3.8-flash-low", Effort: "low"}, id: "gemini-3.8-flash-low", provider: "google", route: "google", effort: "low"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Resolve(tc.role, tc.options)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v; want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.ID != tc.id || s.Provider != tc.provider || s.Route != tc.route || s.NativeEffort != tc.effort {
				t.Errorf("unexpected selection %+v", s)
			}
			if tc.effort == "" && s.Alternative == "" {
				t.Error("endpoint effort default wasn't explained")
			}
		})
	}
}

func TestLatestUsesEligibleAccountMetadata(t *testing.T) {
	models := []Model{
		{Provider: "openai", ID: "gpt-6-astra", Released: day(2026, time.January, 1)},
		{Provider: "openai", ID: "gpt-6.3-astra", Released: day(2026, time.November, 25), Snapshot: "build-123", Immutable: true},
		{Provider: "openai", ID: "gpt-6.4-astra-preview", Released: day(2026, time.December, 1)},
		{Provider: "openai", ID: "gpt-6.5-astra", Released: day(2026, time.December, 2), Unavailable: true},
		{Provider: "openai", Route: "lab", ID: "gpt-7-astra", Released: day(2026, time.December, 3)},
	}
	o := Options{Models: models, Model: "astra@latest", Routes: map[string]string{"lab": "bound"}}
	selected, err := Resolve("orchestrator", o)
	if err != nil || selected.ID != "gpt-6.3-astra" || selected.Moving || selected.Snapshot != "build-123" {
		t.Fatalf("eligible latest = %+v, %v", selected, err)
	}
	o.Preview = true
	selected, err = Resolve("orchestrator", o)
	if err != nil || selected.ID != "gpt-6.4-astra-preview" || !selected.Moving {
		t.Fatalf("preview latest = %+v, %v", selected, err)
	}
	o.Preview, o.Model = false, "astra"
	selected, err = Resolve("orchestrator", o)
	if err != nil || selected.ID != "gpt-6.3-astra" {
		t.Fatalf("bare eligible family = %+v, %v", selected, err)
	}
	o = Options{Models: []Model{{Provider: "openai", ID: "gpt-6.10-astra"}, {Provider: "openai", ID: "gpt-6.9-astra"}}}
	selected, err = Resolve("orchestrator", o)
	if err != nil || selected.ID != "gpt-6.10-astra" {
		t.Fatalf("latest without release dates = %+v, %v", selected, err)
	}
}

func TestLatestIsIndependentOfInventoryOrder(t *testing.T) {
	releases := []Model{
		{Provider: "openai", ID: "gpt-6.4-astra", Released: day(2026, time.November, 20)},
		{Provider: "openai", ID: "gpt-6.3-astra", Released: day(2026, time.December, 20)},
		{Provider: "openai", ID: "gpt-6.3.5-astra"},
	}
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		models := []Model{releases[order[0]], releases[order[1]], releases[order[2]]}
		s, err := Resolve("orchestrator", Options{Models: models})
		if err != nil || s.ID != "gpt-6.3-astra" {
			t.Errorf("order %v = %q, %v; expected newest dated release", order, s.ID, err)
		}
	}
}

func TestFamilyRulesAgreeWithTheSeed(t *testing.T) {
	for _, m := range catalogData().models {
		if m.Family == "" || m.Provider == "cursor" || m.Provider == "openai" {
			continue
		}
		if got := modelFamily(m.Provider, m.ID); got != m.Family {
			t.Errorf("%s/%s resolves to family %q, want %q", m.Provider, m.ID, got, m.Family)
		}
		if got := modelFamily(m.Provider, m.ID+"-0101"); got != m.Family {
			t.Errorf("%s/%s with a date tail resolves to %q, want %q", m.Provider, m.ID, got, m.Family)
		}
		if got := modelFamily(m.Provider, m.ID+"-vision-exp"); got != "" {
			t.Errorf("%s/%s-vision-exp is a different product but resolves to %q", m.Provider, m.ID, got)
		}
	}
}

func TestFamilyRulesKeepProductLinesApart(t *testing.T) {
	for _, c := range []struct{ provider, id, want string }{
		{"xai", "grok-4.7", "grok"}, {"xai", "grok-5", "grok"}, {"xai", "grok-build-0.1", ""},
		{"zai", "glm-5.3", "glm"}, {"zai", "glm-5.4", "glm"}, {"zai", "glm-5v-turbo", ""}, {"zai", "glm-4.5-air", ""}, {"zai", "glm-5.4-flash", "glm-flash"},
		{"deepseek", "deepseek-v4-flash", "flash"}, {"deepseek", "deepseek-v4-flash-vision-exp", ""}, {"deepseek", "deepseek-v5-pro", "pro"},
		{"google", "gemini-5-carbon", "carbon"}, {"google", "gemini-4-carbon-preview", "carbon"}, {"google", "gemini-3.8-flash-low", ""},
		{"alibaba", "qwen5-max", "max"}, {"alibaba", "qwen-plus", "plus"}, {"alibaba", "qwen3-vl-plus", ""},
		{"moonshot", "kimi-k3.2-pro", "k3"}, {"moonshot", "kimi-k2.6", "k2.6"},
	} {
		if got := modelFamily(c.provider, c.id); got != c.want {
			t.Errorf("%s/%s = %q, want %q", c.provider, c.id, got, c.want)
		}
	}
	models := []Model{
		{Provider: "zai", Route: "zai", ID: "glm-5.3", Family: "glm"},
		{Provider: "zai", Route: "zai", ID: "glm-5v-turbo", Family: modelFamily("zai", "glm-5v-turbo"), Released: day(2027, 1, 1)},
	}
	s, err := Resolve("builder", Options{Provider: "zai", Model: "glm@latest", Models: models})
	if err != nil || s.ID != "glm-5.3" {
		t.Errorf("glm@latest = %+v, %v; must not pick a variant", s, err)
	}
}

func TestNewReleasesAndSmallTiersResolve(t *testing.T) {
	cases := []struct{ provider, selector, want string }{
		{"anthropic", "haiku", "claude-haiku-5-5"},
		{"anthropic", "haiku@latest", "claude-haiku-5-5"},
		{"openai", "terra@latest", "gpt-6.1-terra"},
		{"moonshot", "k3@latest", "kimi-k3.1-pro"},
		{"google", "gemini-flash-lite@latest", "gemini-3.5-flash-lite"},
	}
	for _, c := range cases {
		got, err := Resolve("builder", Options{Provider: c.provider, Model: c.selector})
		if err != nil || got.ID != c.want {
			t.Errorf("%s %s = %+v, %v, want %s", c.provider, c.selector, got, err, c.want)
		}
	}
	inventory := inventoryModels([]Model{{ID: "claude-haiku-5-6", Provider: "anthropic"}, {ID: "kimi-k3.2-pro", Provider: "moonshot"}, {ID: "gpt-6.3-terra", Provider: "openai"}})
	for _, m := range inventory[len(inventory)-3:] {
		if m.Family == "" {
			t.Errorf("inventory model %s has no family", m.ID)
		}
	}
}

func TestEffortEnumAndTieBreak(t *testing.T) {
	if e, err := ParseEffort(" XHigh "); err != nil || e != EffortXHigh || e.Rank() != 3 {
		t.Fatalf("ParseEffort = %v, %v", e, err)
	}
	if _, err := ParseEffort("max"); err == nil || !strings.Contains(err.Error(), "low, medium, high, xhigh") {
		t.Fatalf("error does not list the values: %v", err)
	}
	// Only low and high exist; the default medium is equally near both and
	// resolves upward by design.
	m := Model{ID: "tie", Efforts: map[string]string{"low": "l", "high": "h"}}
	var s Selection
	if err := selectEffort(&s, m, "medium", ""); err != nil || s.Effort != "high" || s.NativeEffort != "h" {
		t.Fatalf("tie resolved to %+v, %v", s, err)
	}
}

func day(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

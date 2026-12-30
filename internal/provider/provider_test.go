package provider

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestOf(t *testing.T) {
	tests := []struct{ model, hint, want string }{
		{"claude-opus-4-1", "", "anthropic"},
		{"anthropic/claude-3-5-sonnet", "openrouter", "anthropic"},
		{"gpt-5", "", "openai"}, {"o3-mini", "", "openai"}, {"o4-mini", "", "openai"},
		{"codex-mini", "", "openai"}, {"chatgpt-4o", "", "openai"}, {"o1", "", "openai"},
		{"gemini-2.5-pro", "", "google"}, {"gemma-3", "", "google"},
		{"mistral-large", "", "mistral"}, {"codestral-latest", "", "mistral"},
		{"deepseek-chat", "", "deepseek"}, {"grok-4", "", "xai"},
		{"kimi-k2", "", "moonshot"}, {"glm-4.6", "", "zai"}, {"qwen3-coder", "", "alibaba"},
		{"mystery", "Groq", "groq"}, {"mystery", "", "other"}, {"MYSTERY", " ", "other"},
		{"CLAUDE-X", "", "anthropic"},
	}
	for _, test := range tests {
		if got := Of(test.model, test.hint); got != test.want {
			t.Errorf("Of(%q, %q) = %q, want %q", test.model, test.hint, got, test.want)
		}
	}
}

func TestLookup(t *testing.T) {
	if info, ok := Lookup(" Anthropic "); !ok || info.ID != "anthropic" {
		t.Fatalf("Lookup(Anthropic) = %v, %v", info.ID, ok)
	}
	if _, ok := Lookup("nobody"); ok {
		t.Fatal("Lookup(nobody) found a provider")
	}
}

func TestRegistryIsConsistent(t *testing.T) {
	if err := Check(); err != nil {
		t.Fatal(err)
	}
	colour := regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	seen := map[string]bool{}
	for _, info := range All() {
		if seen[info.ID] || info.ID != strings.ToLower(info.ID) || info.Name == "" {
			t.Errorf("%s: duplicate, upper-case or unnamed", info.ID)
		}
		seen[info.ID] = true
		if len(info.Endpoints) > 0 && info.Host == "" {
			t.Errorf("%s: an endpoint needs a host", info.ID)
		}
		if len(info.Sources) == 0 {
			t.Errorf("%s: no source cited", info.ID)
		}
		if len(info.Families) > 0 && len(info.Unverified) == 0 {
			t.Errorf("%s: model-name families must be cited or listed as unverified", info.ID)
		}
		if !colour.MatchString(info.Color) || strings.Contains(info.Host, "/") {
			t.Errorf("%s: colour %q or host %q is malformed", info.ID, info.Color, info.Host)
		}
		if info.LogsOnly() && len(info.Notes) == 0 {
			t.Errorf("%s: logs-only providers need a note saying why", info.ID)
		}
		if info.LongContext == LongContextTiered && info.LongThreshold == 0 {
			t.Errorf("%s: tiered long context needs a threshold", info.ID)
		}
		for _, endpoint := range info.Endpoints {
			if !strings.HasPrefix(endpoint.Path, "/") || endpoint.Source.URL == "" || endpoint.Source.Checked == "" {
				t.Errorf("%s: endpoint %q lacks a path or citation", info.ID, endpoint.Path)
			}
			if endpoint.Key == KeyAdmin && len(endpoint.Env) == 0 {
				t.Errorf("%s: admin endpoint %q names no variable", info.ID, endpoint.Path)
			}
		}
		if info.Catalog != nil && (info.Catalog.Provider != info.ID || len(info.Catalog.Sources) == 0) {
			t.Errorf("%s: catalog mismatched or uncited", info.ID)
		}
	}
	if len(Catalogs()) != 6 {
		t.Errorf("Catalogs() has %d entries, want 6", len(Catalogs()))
	}
}

func TestStale(t *testing.T) {
	asOf, _ := time.Parse(time.DateOnly, AsOf())
	const after = 90 * 24 * time.Hour
	tests := []struct {
		days  int
		after time.Duration
		want  bool
	}{{0, after, false}, {90, after, false}, {91, after, true}, {3650, 0, false}, {3650, -time.Hour, false}}
	for _, test := range tests {
		if got := Stale(asOf.AddDate(0, 0, test.days), test.after); got != test.want {
			t.Errorf("Stale(+%d days, after %v) = %v, want %v", test.days, test.after, got, test.want)
		}
	}
}

func TestParsers(t *testing.T) {
	if _, err := ParseFunding("prepaid"); err != nil {
		t.Error(err)
	}
	if _, err := ParseFunding("free"); err == nil || !strings.Contains(err.Error(), "subscription") {
		t.Errorf("error should list valid values: %v", err)
	}
	for _, check := range []func() error{
		func() error { _, err := ParseCacheRule("read-discount"); return err },
		func() error { _, err := ParseLongContext("tiered"); return err },
		func() error { _, err := ParseTierEffect("premium"); return err },
		func() error { _, err := ParseEndpointKind("cost"); return err },
		func() error { _, err := ParseKeyKind("admin"); return err },
		func() error { _, err := ParseMatchKind("prefix"); return err },
	} {
		if err := check(); err != nil {
			t.Error(err)
		}
	}
}

package settings

import (
	"agenttricks/internal/failure"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// sampleValue picks a value the setting accepts that differs from its default.
func sampleValue(spec Spec) string {
	switch spec.Kind {
	case KindEnum, KindList:
		for _, v := range spec.Values {
			if v != spec.Default {
				return v
			}
		}
		return spec.Values[0] // the only value there is
	case KindBool:
		if spec.Default == "true" {
			return "false"
		}
		return "true"
	case KindInt:
		for n := spec.minimum() + 1; ; n++ {
			if max, ok := spec.maximum(); ok && n > max {
				return strconv.Itoa(spec.minimum())
			}
			if strconv.Itoa(n) != spec.Default {
				return strconv.Itoa(n)
			}
		}
	case KindDuration:
		return "7s"
	case KindLayout:
		return "!activity:compact"
	}
	return "sample-value"
}

// concreteKey turns a family pattern into a name a user could type.
func concreteKey(name string) string {
	switch name {
	case "role.ROLE.model":
		return "role.builder.model"
	case "role.ROLE.effort":
		return "role.builder.effort"
	}
	if group, rest, ok := strings.Cut(name, "."); ok && rest == "NAME" {
		return group + ".sample"
	}
	return name
}

// A setting added to the registry with one row must work everywhere: set, read
// back, written to a file, loaded and unset again (CLAUDE.md R11).
func TestEverySettingCanBeSetReadWrittenLoadedAndUnset(t *testing.T) {
	for _, spec := range Specs() {
		t.Run(spec.Name, func(t *testing.T) {
			key := concreteKey(spec.Name)
			value := sampleValue(spec)
			want, err := normalizeValue(spec, value)
			if err != nil {
				t.Fatal(err)
			}
			_, named := namedFamily(key)

			cfg := Default()
			if err := cfg.Set(key, value, "test"); err != nil {
				t.Fatalf("Set(%s, %q): %v", key, value, err)
			}
			if !named && cfg.Option(key) != want {
				t.Fatalf("Option(%s) = %q, want %q", key, cfg.Option(key), want)
			}
			// A made-up model name cannot resolve, so only the others are read back.
			if _, err := cfg.Inspect(key, nil); err != nil && !slices.Contains([]string{"model", "effort", "role.ROLE.model", "role.ROLE.effort"}, spec.Name) {
				t.Fatalf("Inspect(%s): %v", key, err)
			}

			project := filepath.Join(t.TempDir(), "project")
			if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			// What acts on the machine is switched on in the user's file only.
			user := slices.Contains(consentKeys, key)
			t.Setenv("AX_CONFIG_HOME", t.TempDir())
			if user {
				if err := Write(project, "", key, value, false); err == nil || !strings.Contains(strings.Join(failure.Lines(err), "\n"), "hint: add --user") {
					t.Fatalf("Write(%s) to the project file: %v, want an error naming --user", key, err)
				}
			}
			if err := Write(project, "", key, value, user); err != nil {
				t.Fatalf("Write(%s): %v", key, err)
			}
			loaded, err := Load(project, "", "")
			if err != nil {
				t.Fatalf("Load after writing %s: %v", key, err)
			}
			if !named && loaded.Option(key) != want {
				t.Fatalf("loaded Option(%s) = %q, want %q", key, loaded.Option(key), want)
			}
			if source := loaded.Sources[key]; source == "" || source == builtInSource {
				t.Fatalf("loaded %s has source %q, want the config file", key, source)
			}
			if err := Unset(project, "", key, user); err != nil {
				t.Fatalf("Unset(%s): %v", key, err)
			}
			again, err := Load(project, "", "")
			if err != nil {
				t.Fatalf("Load after unsetting %s: %v", key, err)
			}
			if !named && key != "harness" && again.Option(key) != spec.Default {
				t.Fatalf("after unset Option(%s) = %q, want default %q", key, again.Option(key), spec.Default)
			}
			if source := again.Sources[key]; source != "" && !strings.HasPrefix(source, builtInSource) {
				t.Fatalf("after unset %s still comes from %q", key, source)
			}
		})
	}
}

const olderConfig = `harness = "claude"
provider = "anthropic"
model = "anthropic/sonnet"
effort = "high"
counts = "total"
agents = 3
max_parallel = 6
repairs = 2
preview = true
phases = ["review", "fix"]

[output]
plan = "table"
expand = "markdown"

[inventory]
endpoint = "http://localhost:11434"
account = "home"
route = "local"
api = "ollama"

[on_model_change]
history = "archive-and-start-fresh"
model_overrides = "revalidate"

[role.reviewer]
model = "anthropic/opus"
effort = "xhigh"

[feature]
review = false

[alias]
quick = "anthropic/haiku"

[route]
local = "http://localhost:11434"

[abbreviation]
q = "plan"
`

func TestConfigFileWithEveryOlderKeyStillLoads(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".ax"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".ax", "config.toml"), []byte(olderConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(project, "", "")
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"harness", cfg.Harness == "claude"},
		{"provider", cfg.Provider == "anthropic"},
		{"counts", cfg.CountMode == "total"},
		{"agents", cfg.Headcount != nil && *cfg.Headcount == 3},
		{"max_parallel", cfg.MaxParallel == 6},
		{"repairs", cfg.Repairs == 2},
		{"preview", cfg.Preview},
		{"phases", slices.Equal(cfg.Phases, []string{"review", "fix"})},
		{"output.plan", cfg.PlanFormat == "table"},
		{"output.expand", cfg.ExpandFormat == "markdown"},
		{"inventory.endpoint", cfg.Inventory.Endpoint == "http://localhost:11434"},
		{"inventory.account", cfg.Inventory.Account == "home"},
		{"inventory.route", cfg.Inventory.Route == "local"},
		{"inventory.api", cfg.Inventory.Format == "ollama"},
		{"on_model_change.history", cfg.OnModelChange == "archive-and-start-fresh"},
		{"role.reviewer.model", cfg.Roles["reviewer"].Model == "anthropic/opus"},
		{"role.reviewer.effort", cfg.Roles["reviewer"].Effort == "xhigh"},
		{"effort", cfg.Roles["builder"].Effort == "high"},
		{"feature.review", !cfg.Enabled("review")},
		{"alias.quick", cfg.Aliases["quick"] == "anthropic/haiku"},
		{"route.local", cfg.Routes["local"] != ""},
		{"abbreviation.q", cfg.Abbreviations["q"] == "plan"},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("older key %s did not load: %+v", c.name, cfg)
		}
	}
}

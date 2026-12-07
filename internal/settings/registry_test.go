package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestRegisteredSettingsValidateAndStore(t *testing.T) {
	cases := []struct {
		key, value string
		ok         bool
	}{
		{"awake.auto", "Working", true}, {"awake.auto", "sometimes", false},
		{"awake.inhibit", `["idle","display"]`, true}, {"awake.inhibit", "idle,nap", false},
		{"awake.battery_floor", "20", true}, {"awake.battery_floor", "-1", false},
		{"awake.timeout", "90s", true}, {"awake.timeout", "soon", false},
		{"notify.channel", "both", true}, {"notify.channel", "", false},
		{"suggest.show", "all", true}, {"models.stale_after", "48h", true},
		{"reset.backups", "5", true}, {"output.plan", "table", true}, {"output.plan", "pretty", false},
		{"preview", "yes", true}, {"role.builder.effort", "XHIGH", true}, {"role.builder.effort", "max", false},
	}
	for _, c := range cases {
		cfg := Default()
		err := cfg.Set(c.key, c.value, "test")
		if (err == nil) != c.ok {
			t.Errorf("Set(%s, %q) error = %v, want ok=%v", c.key, c.value, err, c.ok)
		}
	}
	cfg := Default()
	if got := cfg.Option("awake.timeout"); got != "12h" {
		t.Fatalf("default awake.timeout = %q", got)
	}
	if err := cfg.Set("awake.inhibit", `["idle","lid"]`, "repo"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.OptionList("awake.inhibit"), []string{"idle", "lid"}) || cfg.Sources["awake.inhibit"] != "repo" {
		t.Fatalf("not stored: %v %v", cfg.Options, cfg.Sources)
	}
}

func TestRegistryHasNoDuplicatesAndDefaultsPass(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range Specs() {
		if seen[spec.Name] {
			t.Errorf("duplicate setting %s", spec.Name)
		}
		seen[spec.Name] = true
		if spec.Category == "" || spec.Meaning == "" {
			t.Errorf("%s lacks category or meaning", spec.Name)
		}
		if spec.Default == "" && (spec.Kind == KindInt || spec.Kind == KindBool || spec.Kind == KindDuration) &&
			spec.Name != "agents" {
			t.Errorf("%s has no default", spec.Name)
		}
		if spec.Default != "" {
			if err := spec.Check(spec.Default); err != nil {
				t.Errorf("default of %s is invalid: %v", spec.Name, err)
			}
		}
	}
	if len(Groups()) < 5 {
		t.Fatalf("groups: %v", Groups())
	}
}

func TestOptionsRoundTripThroughFile(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	for _, kv := range [][2]string{{"awake.inhibit", "idle,display"}, {"notify.after", "30s"}, {"reset.backups", "7"}, {"suggest.show", "all"}} {
		if err := Write(project, "", kv[0], kv[1], false); err != nil {
			t.Fatalf("write %s: %v", kv[0], err)
		}
	}
	path, _ := Path(project, false)
	data, _ := os.ReadFile(path)
	for _, want := range []string{`inhibit = ["idle","display"]`, "backups = 7", `show = "all"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("config lacks %q:\n%s", want, data)
		}
	}
	cfg, err := Load(project, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OptionInt("reset.backups") != 7 || cfg.Option("suggest.show") != "all" ||
		cfg.OptionList("awake.inhibit")[1] != "display" || cfg.Sources["reset.backups"] == "" {
		t.Fatalf("options lost: %v", cfg.Options)
	}
	if err := Write(project, "", "reset.backups", "bad", false); err == nil {
		t.Fatal("accepted a bad integer")
	}
	for _, key := range []string{"awake.inhibit", "notify.after", "reset.backups", "suggest.show"} {
		if err := Unset(project, "", key, false); err != nil {
			t.Fatal(err)
		}
	}
	data, _ = os.ReadFile(path)
	if strings.Contains(string(data), "[") {
		t.Fatalf("unset left empty sections:\n%s", data)
	}
}

func TestRegressionsInValueChecks(t *testing.T) {
	cfg := Default()
	if err := cfg.Set("role.builder.model", "", "test"); err == nil {
		t.Error("an empty role model must be rejected")
	}
	if err := cfg.Set("awake.battery_floor", "101", "test"); err == nil {
		t.Error("battery_floor above 100 must be rejected")
	}
	if err := cfg.Set("awake.battery_floor", "100", "test"); err != nil {
		t.Errorf("battery_floor 100: %v", err)
	}
	if err := cfg.Set("max_parallel", "007", "test"); err != nil || cfg.MaxParallel != 7 {
		t.Errorf("007 = %d, %v; want 7", cfg.MaxParallel, err)
	}
	spec, _ := Lookup("reset.backups")
	if got, err := spec.Normalize("007"); err != nil || got != "7" {
		t.Errorf("Normalize(007) = %q, %v", got, err)
	}
	literal, err := writeLiteral("reset.backups", "007")
	if err != nil || literal != "7" {
		t.Errorf("writeLiteral(007) = %q, %v; must stay a valid TOML integer", literal, err)
	}
	spec, _ = Lookup("hook.events")
	if spec.Default != "session-start,session-end,prompt,stop,input-needed" {
		t.Errorf("hook.events default = %q", spec.Default)
	}
}

func TestConfigShowPrintsRoleValuesWithoutGoMapSyntax(t *testing.T) {
	cfg := Default()
	s, err := cfg.Inspect("effort", nil)
	if err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprint(s.Value)
	if strings.Contains(text, "map[") || !strings.Contains(text, "orchestrator=") {
		t.Errorf("effort prints as %q", text)
	}
	if data, err := json.Marshal(s.Value); err != nil || !strings.HasPrefix(string(data), "{") {
		t.Errorf("effort JSON = %s, %v", data, err)
	}
}

func TestHarnessHintComesFromTheHostTable(t *testing.T) {
	spec, _ := Lookup("harness")
	for _, name := range []string{"codex", "claude", "zed", "vscode", "hermes", "antigravity"} {
		if name == "antigravity" {
			continue
		}
		if !strings.Contains(spec.Accepts(), name) {
			t.Errorf("harness hint %q lacks %s", spec.Accepts(), name)
		}
	}
}

func TestWorkflowNamesListEveryCanonicalWorkflow(t *testing.T) {
	names := WorkflowNames()
	for _, name := range []string{"build", "review", "fix", "orchestration"} {
		if !slices.Contains(names, name) {
			t.Errorf("WorkflowNames lacks %s", name)
		}
	}
	for _, name := range names {
		if w, ok := LookupWorkflow(name); !ok || w.Name != name {
			t.Errorf("%s does not resolve to itself", name)
		}
	}
}

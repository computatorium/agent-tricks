package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestLoadLayers(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	putConfig(t, project, true, `
[profile.daily.role.reviewer]
model = "independent-reviewer"

[profile.daily]
model = "user-general"
default_harness = "codex"
phases = [
    'review',
    "integrate", # Leave room for another phase.
]

[profile.daily.workflow.build]
effort = "high"
max_parallel = 5
harness = "pi"

[harness.pi]
repairs = 2

[harness.codex]
repairs = 3

[profile."team.test"]
`)
	repo := putConfig(t, project, false, `
[profile.daily]
max_parallel = 4
agents = +1_200

[profile.daily.role.builder]
model = "project-builder"

[profile.daily.harness.pi]
max_parallel = 3
repairs = 4

[workflow.build.role.builder]
model = "workflow-builder"

[override]
preview = true
`)
	cfg, err := Load(project, "", "build")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "daily" || cfg.Harness != "pi" || cfg.MaxParallel != 5 ||
		cfg.Headcount == nil || *cfg.Headcount != 1200 || cfg.Repairs != 4 || !cfg.Preview {
		t.Fatalf("effective config = %+v", cfg)
	}
	if cfg.Roles["builder"].Model != "workflow-builder" ||
		cfg.Roles["reviewer"].Model != "independent-reviewer" ||
		cfg.Roles["reviewer"].Effort != "high" ||
		!slices.Equal(cfg.Phases, []string{"review", "integrate"}) {
		t.Fatalf("roles = %+v, phases = %v", cfg.Roles, cfg.Phases)
	}
	if source := cfg.Sources["role.builder.model"]; !strings.HasPrefix(source, repo+":") ||
		!strings.HasSuffix(source, "(workflow.build.role.builder.model)") {
		t.Fatalf("builder model source = %q", source)
	}
	explicit, err := LoadFor(project, "daily", "build", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if explicit.Harness != "codex" || explicit.Repairs != 3 ||
		explicit.Sources["harness"] != "invocation harness" {
		t.Fatalf("invocation harness = %+v", explicit)
	}
	names, err := Profiles(project)
	if err != nil || !slices.Equal(names, []string{"budget", "daily", "team.test"}) {
		t.Fatalf("Profiles = %v, %v", names, err)
	}
}

func TestBudgetProfileKeepsOtherRolesIndependent(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	for _, host := range []string{"codex", "claude", "pi", "agy"} {
		t.Run(host, func(t *testing.T) {
			daily, err := LoadFor(project, "daily", "", host)
			if err != nil {
				t.Fatal(err)
			}
			budget, err := LoadFor(project, "budget", "", host)
			if err != nil {
				t.Fatal(err)
			}
			builder := budget.Roles["builder"]
			if builder.Effort != "low" || budget.Sources["role.builder.effort"] != "built-in: budget" {
				t.Fatalf("budget builder = %+v", builder)
			}
			if host == "codex" && builder.Model != "luna@latest" ||
				host == "agy" && builder.Model != "google/gemini-3.8-flash-low" {
				t.Fatalf("budget model = %+v", builder)
			}
			for role, settings := range daily.Roles {
				if role != "builder" && budget.Roles[role] != settings {
					t.Errorf("budget changed %s from %+v to %+v", role, settings, budget.Roles[role])
				}
			}
		})
	}
}

func TestWritePreservesConfigAndSerializesWriters(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	original := "# Hand-written profile\r\n[profile.daily]\r\nharness = 'pi' # default adapter\r\n" +
		"max_parallel  =  4   # host budget\r\n\r\n# Independent reviewer\r\n" +
		"[profile.daily.role.reviewer]\r\nmodel = 'opus'\r\n"
	path := putConfig(t, project, false, original)
	if err := Write(project, "", "max_parallel", "8", false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(original, "=  4", "=  8", 1)
	if string(data) != want {
		t.Fatalf("wrote %q, want %q", data, want)
	}
	if err := Write(project, "daily", "harness.pi.repairs", "6", false); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "default_harness = 'pi' # default adapter\r\n") {
		t.Fatalf("legacy harness assignment lost: %s", data)
	}
	for key, value := range map[string]string{
		"override.feature.eval.internal": "off",
		"phases":                         "review,fix",
	} {
		if err := Write(project, "", key, value, true); err != nil {
			t.Fatal(err)
		}
	}

	const writers = 12
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Go(func() {
			key := fmt.Sprintf("alias.team.%d", i)
			errs <- Write(project, "daily", key, "lab/team/Model.v2:Exact", false)
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(project, "daily", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness != "pi" || cfg.MaxParallel != 8 || cfg.Repairs != 6 ||
		cfg.Roles["reviewer"].Model != "opus" || len(cfg.Aliases) != writers ||
		cfg.Enabled("eval.internal") || !slices.Equal(cfg.Phases, []string{"review", "fix"}) {
		t.Fatalf("effective config = %+v", cfg)
	}
	for name, model := range cfg.Aliases {
		if !strings.HasPrefix(name, "team.") || model != "lab/team/Model.v2:Exact" {
			t.Fatalf("invalid alias %q = %q", name, model)
		}
	}
}

func TestConfigErrorsIdentifySource(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	tests := []struct {
		name, input, want string
	}{
		{"duplicate", "[profile.daily]\nrepairs = 2\nrepairs = 4", ":3: profile.daily.repairs is already defined"},
		{"table conflict", "harness = 'pi'\n[harness.pi]", ":2: harness is already a value"},
		{"malformed escape", "provider = \"bad\\x20name\"", ":1: invalid string escape"},
		{"malformed array", "phases = [\n    'review',\n    true\n]", ":3: expected a quoted array item"},
		{"wrong type", "[override]\nmax_parallel = '2'", ":2 (override.max_parallel): max_parallel requires a decimal integer"},
		{"bad role", "[profile.daily.role.robot]\neffort = 'high'", ":2 (profile.daily.role.robot.effort): unknown role setting"},
		{"dynamic path", "[profile.daily.alias.foo]\nbar = 'sol'", ":2 (profile.daily.alias.foo.bar): invalid setting path"},
		{"recursive harness", "[harness.pi]\ndefault_harness = 'codex'", ":2 (harness.pi.default_harness): a harness section cannot select the harness"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := putConfig(t, project, false, tc.input)
			_, err := Load(project, "", "")
			if err == nil || !strings.Contains(err.Error(), path+tc.want) {
				t.Fatalf("Load error = %v, want %q", err, path+tc.want)
			}
		})
	}
}

func putConfig(t *testing.T, project string, user bool, text string) string {
	t.Helper()
	path, err := Path(project, user)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUnsetRetainsCommentsAndFallsBack(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	original := "[profile.daily]\r\n  phases = [\r\n  'review', 'fix'\r\n  ] # manual note\r\n" + "\r\n[profile.daily.abbreviation]\r\nq = 'plan'\r\n[profile.other.abbreviation]\r\nq = 'expand'\r\n"
	path := putConfig(t, project, false, original)
	if err := Write(project, "", "abbreviation.q", "run", true); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"phases", "abbreviation.q"} {
		if err := Unset(project, "daily", key, false); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "[profile.daily]\r\n  # manual note\r\n\r\n[profile.other.abbreviation]\r\nq = 'expand'\r\n"
	if string(data) != want {
		t.Fatalf("got %q, want %q", data, want)
	}
	cfg, err := Load(project, "daily", "")
	if err != nil || cfg.Abbreviations["q"] != "run" {
		t.Fatalf("lower layer lost: %+v, %v", cfg, err)
	}
	if err := Unset(project, "daily", "abbreviation.q", false); err == nil {
		t.Fatal("reported removing an inherited setting")
	}
}

// R11: a project settings file, which arrives with a clone, cannot switch on
// something that acts on the machine; only the user's own file can.
func TestProjectFileCannotSwitchOnWhatActsOnTheMachine(t *testing.T) {
	const projectText = "[notify]\nchannel = 'both'\n[awake]\nauto = 'session'\n[hook]\ncontext = 'brief'\n[feature]\nhook = true\nreview = true\n"
	tests := []struct {
		name, user                 string
		channel, auto, hookContext string
		hookEnabled                bool
	}{
		{"user silent", "", "off", "off", "off", true},
		{"user allowed", "[notify]\nchannel = 'in'\n[awake]\nauto = 'working'\n[hook]\ncontext = 'brief'\n", "in", "session", "brief", true},
		{"user disabled the feature", "[feature]\nhook = false\n", "off", "off", "off", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project := t.TempDir()
			t.Setenv("AX_CONFIG_HOME", t.TempDir())
			putConfig(t, project, true, test.user)
			path := putConfig(t, project, false, projectText)
			cfg, err := Load(project, "", "")
			if err != nil {
				t.Fatal(err)
			}
			if got := [3]string{cfg.Option("notify.channel"), cfg.Option("awake.auto"), cfg.Option("hook.context")}; got != [3]string{test.channel, test.auto, test.hookContext} {
				t.Errorf("channel, auto, context = %v", got)
			}
			if cfg.Enabled("hook") != test.hookEnabled || !cfg.Enabled("review") {
				t.Errorf("hook enabled = %t, review enabled = %t", cfg.Enabled("hook"), cfg.Enabled("review"))
			}
			refused := strings.Contains(cfg.Sources["notify.channel"], path) && strings.Contains(cfg.Sources["notify.channel"], "ignored")
			if refused != (test.channel != "both") {
				t.Errorf("source of notify.channel = %q", cfg.Sources["notify.channel"])
			}
		})
	}
	t.Run("a project file may switch it off", func(t *testing.T) {
		project := t.TempDir()
		t.Setenv("AX_CONFIG_HOME", t.TempDir())
		putConfig(t, project, true, "[notify]\nchannel = 'both'\n")
		putConfig(t, project, false, "[notify]\nchannel = 'off'\n")
		if cfg, err := Load(project, "", ""); err != nil || cfg.Option("notify.channel") != "off" {
			t.Errorf("channel = %q, %v", cfg.Option("notify.channel"), err)
		}
	})
}

func TestProjectNotificationChannelsAreWithinUserConsent(t *testing.T) {
	for _, tc := range []struct{ user, project, want string }{
		{"in", "out", "in"}, {"out", "in", "out"}, {"out", "both", "out"},
		{"both", "out", "out"}, {"both", "in", "in"}, {"in", "off", "off"},
	} {
		project := t.TempDir()
		t.Setenv("AX_CONFIG_HOME", t.TempDir())
		putConfig(t, project, true, "[notify]\nchannel = '"+tc.user+"'\n")
		putConfig(t, project, false, "[notify]\nchannel = '"+tc.project+"'\n")
		cfg, err := Load(project, "", "")
		if err != nil || cfg.Option("notify.channel") != tc.want {
			t.Errorf("user %s project %s: %s, %v", tc.user, tc.project, cfg.Option("notify.channel"), err)
		}
	}
}

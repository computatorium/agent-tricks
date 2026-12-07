package dirs

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOverridesMoveEachRootAndAreMadeAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	tests := []struct {
		variable string
		get      func() (string, error)
	}{{StateVariable, State}, {CacheVariable, Cache}, {ConfigVariable, Config}}
	for _, test := range tests {
		t.Setenv(test.variable, "relative")
		got, err := test.get()
		if err != nil || !filepath.IsAbs(got) || filepath.Base(got) != "relative" {
			t.Errorf("%s=relative gave %q, %v", test.variable, got, err)
		}
		if !Overridden(test.variable) {
			t.Errorf("%s is set and not reported as overridden", test.variable)
		}
	}
}

func TestDefaultsLieUnderTheUserDirectories(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{StateVariable, CacheVariable, ConfigVariable} {
		t.Setenv(name, "")
	}
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(name, home)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	state, _ := State()
	config, _ := Config()
	cache, _ := Cache()
	for name, dir := range map[string]string{"state": state, "config": config, "cache": cache} {
		if !strings.HasPrefix(dir, home) {
			t.Errorf("%s directory %q is outside the home %q", name, dir, home)
		}
	}
	if state != filepath.Join(config, "state") || filepath.Base(cache) != "ax" {
		t.Errorf("state %q, config %q, cache %q", state, config, cache)
	}
	if settings, _ := UserSettings(); settings != filepath.Join(config, SettingsFile) {
		t.Errorf("user settings at %q", settings)
	}
}

func TestProjectDirectoriesAreRecognisedByName(t *testing.T) {
	t.Setenv(StateVariable, t.TempDir())
	one, err := Project("/work/one")
	if err != nil {
		t.Fatal(err)
	}
	two, _ := Project("/work/two")
	if one == two || !IsProjectName(filepath.Base(one)) {
		t.Errorf("project directories %q and %q", one, two)
	}
	for _, name := range []string{Awake, Hook, Reset, Integrations, "ABCDEF0123456789abcdef0123456789", "short"} {
		if IsProjectName(name) {
			t.Errorf("%q taken for a project directory", name)
		}
	}
}

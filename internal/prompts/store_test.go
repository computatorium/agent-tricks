package prompts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLayerPrecedenceAndReset(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	const key = "role.builder"
	layers := []struct {
		host string
		user bool
		text string
	}{
		{"", true, "user"}, {"pi", true, "user pi"}, {"", false, "project"}, {"pi", false, "project pi"},
	}
	check := func(host, want string) {
		t.Helper()
		set, err := Load(project, host)
		if err != nil || set[key].Text != want {
			t.Fatalf("%s: got %+v, want %s (%v)", host, set[key], want, err)
		}
	}
	for _, layer := range layers {
		path, err := Update(project, layer.host, layer.user, key, &layer.text)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != layer.text {
			t.Fatal(path, err)
		}
		check("pi", layer.text)
	}
	check("claude", "project")
	for i := len(layers) - 1; i >= 0; i-- {
		layer := layers[i]
		if _, err := Update(project, layer.host, layer.user, key, nil); err != nil {
			t.Fatal(err)
		}
		want := Defaults()[key].Text
		if i > 0 {
			want = layers[i-1].text
		}
		check("pi", want)
	}
}

func TestKeysAndSnippetFiles(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	value := "Compare with the existing implementation.\nKeep literal $(words); and --flags.\n"
	for _, key := range []string{"language.c++", "workflow.my-task"} {
		if _, err := Update(project, "", false, key, &value); err != nil {
			t.Fatal(err)
		}
	}
	set, err := Load(project, "pi")
	if err != nil || set["language.c++"].Text != value {
		t.Fatal(set["language.c++"], err)
	}
	for _, key := range []string{"bad.x", "role.typo", "language.foo/../../x", "workflow.security-review"} {
		if _, err := Update(project, "", false, key, &value); err == nil {
			t.Fatal("accepted", key)
		}
	}
	if _, err := Update(project, "../outside", false, "feature.task", &value); err == nil {
		t.Fatal("accepted escaped host")
	}
	if _, err := Update(project, "", false, "language.c++", new(string)); err == nil {
		t.Fatal("accepted empty snippet")
	}
	unchanged, _ := os.ReadFile(filepath.Join(project, ".ax", "prompts", "language.c++.md"))
	if string(unchanged) != value {
		t.Fatal("invalid write changed previous content")
	}
}

func TestEmbeddedDefaultsDecode(t *testing.T) {
	set, err := loadDefaults()
	if err != nil || len(set) < 30 {
		t.Fatalf("%d built-in prompts, %v", len(set), err)
	}
	for key, entry := range set {
		if entry.Text == "" {
			t.Errorf("%s is empty", key)
		}
	}
}

// A stray README.md or an empty prompt file must not abort every plan.
func TestStrayFilesDoNotBreakLoading(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	dir := filepath.Join(project, ".ax", "prompts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"README.md": "notes", "role.builder.md": "  \n", "notes.md": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set, err := Load(project, "")
	if err != nil || set["role.builder"].Text != Defaults()["role.builder"].Text {
		t.Fatalf("load = %v, builder %+v", err, set["role.builder"])
	}
	if err := os.WriteFile(filepath.Join(dir, "role.typo.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(project, ""); err == nil {
		t.Fatal("a typo in a prompt key must still be reported")
	}
}

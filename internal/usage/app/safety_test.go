package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

func TestOfflineCLIUsesOnlyKeyPresence(t *testing.T) {
	f := newFixture(t)
	r := f.request(map[string]string{"offline": "true"}, "accounts")
	r.Base.Has = nil
	t.Setenv("OPENAI_API_KEY", "test")
	env := r.Base.Env
	r.Base.Env = func(name string) string {
		if name == "OPENAI_API_KEY" {
			t.Fatal("read key value offline")
		}
		return env(name)
	}
	if err := Run(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "OPENAI_API_KEY") {
		t.Errorf("missing key: %s", f.out.String())
	}
}

func TestProjectConfigCannotChooseKeysOrDirs(t *testing.T) {
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A cloned repository tries to send GITHUB_TOKEN to a provider and to
	// read a directory it ships as an account.
	for key, value := range map[string]string{"usage.keys": "openrouter=GITHUB_TOKEN", "usage.dirs": "claude=" + project} {
		if err := settings.Write(project, "", key, value, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := settings.Write("", "", "usage.keys", "deepseek=MY_DEEPSEEK_KEY", true); err != nil {
		t.Fatal(err)
	}
	merged, err := settings.LoadFor(project, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if merged.Option("usage.keys") != "openrouter=GITHUB_TOKEN" {
		t.Fatalf("setup: the project value should win in the merged config, got %q", merged.Option("usage.keys"))
	}
	f := newFixture(t)
	r := f.request(map[string]string{"offline": "true"})
	r.Settings = merged
	session, err := r.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if cfg := session.Config(); cfg.Keys != "deepseek=MY_DEEPSEEK_KEY" || cfg.Dirs != "" {
		t.Errorf("keys %q and dirs %q: only the user-level values may apply", cfg.Keys, cfg.Dirs)
	}
	if got := f.errOut.String(); !strings.Contains(got, "ignoring usage.keys") || !strings.Contains(got, "ignoring usage.dirs") {
		t.Errorf("no warning about the project values: %q", got)
	}
}

const hostile = "x\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009b31m‮evil"

func assertNoControls(t *testing.T, where, text string) {
	t.Helper()
	for _, r := range text {
		if r != '\n' && (unicode.IsControl(r) || (r >= 0x202a && r <= 0x202e)) {
			t.Errorf("%s holds %U: %q", where, r, text)
			return
		}
	}
}

func TestAccountsListingDropsControlCharacters(t *testing.T) {
	var out bytes.Buffer
	s := usage.Snapshot{Accounts: []usage.Account{{Key: "k", Provider: "anthropic", Label: hostile, Plan: hostile, Source: hostile}}}
	accounts(ui.New(&out, ui.Caps{Width: 120}), s)
	assertNoControls(t, "accounts", out.String())
	if !strings.Contains(out.String(), "evil") {
		t.Errorf("visible text lost: %q", out.String())
	}
}

// Where a
// credential was found is provenance, which human output does not show.
func TestAccountsListingLeavesTheSourceToJSON(t *testing.T) {
	var out bytes.Buffer
	s := usage.Snapshot{Accounts: []usage.Account{{Key: "k", Provider: "anthropic", Label: "me", Source: "~/.claude/.credentials.json"}}}
	accounts(ui.New(&out, ui.Caps{Width: 120}), s)
	if strings.Contains(out.String(), "credentials") || strings.Contains(out.String(), "source") {
		t.Errorf("the accounts table shows the credential source:\n%s", out.String())
	}
}

func TestHostileModelNameIsCleanInEveryOutput(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	path := filepath.Join(f.home, ".pi", "agent", "sessions", "p", "a.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(hostile) // cannot fail for a string
	if err := os.WriteFile(path, bytes.ReplaceAll(data, []byte(`"claude-x"`), encoded), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"card", "models", "sessions", "projects"} {
		out, err := f.run(map[string]string{"offline": "true"}, view)
		if err != nil {
			t.Fatal(err)
		}
		assertNoControls(t, view, out)
	}
	f.json = true
	out, err := f.run(map[string]string{"offline": "true"}, "models")
	if err != nil {
		t.Fatal(err)
	}
	assertNoControls(t, "json", out)
	if !json.Valid([]byte(out)) {
		t.Errorf("not JSON: %q", out)
	}
}

func TestCleanWritesOnlyJSONWhenAsked(t *testing.T) {
	for _, mode := range []string{"flag", "output mode"} {
		f := newFixture(t)
		f.recordPi()
		if _, err := f.run(map[string]string{"offline": "true"}); err != nil {
			t.Fatal(err)
		}
		flags := map[string]string{}
		if mode == "flag" {
			flags["json"] = "true"
		} else {
			f.json = true
		}
		out, err := f.run(flags, "clean")
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Directory string   `json:"directory"`
			Removed   []string `json:"removed"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Removed) == 0 || doc.Directory != f.cache {
			t.Errorf("%s: clean output = %q (%v)", mode, out, err)
		}
	}
}

func TestCleanRemovesEveryCachePath(t *testing.T) {
	f := newFixture(t)
	paths, err := usage.CachePaths()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths[:len(paths)-1] {
		for _, name := range []string{path, path + ".123.tmp"} {
			if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := f.run(nil, "clean"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.cache); !errors.Is(err, os.ErrNotExist) {
		entries, _ := os.ReadDir(f.cache)
		t.Errorf("the cache directory remains: %v %v", err, entries)
	}
}

func TestWordsAfterTheViewAreAnError(t *testing.T) {
	f := newFixture(t)
	if _, err := f.run(map[string]string{"offline": "true"}, "models", "extra"); err == nil {
		t.Error("an extra word was ignored")
	}
}

func TestVariableNames(t *testing.T) {
	for text, want := range map[string]bool{"A": true, "_a1": true, "1a": false, "": false, "A-B": false, "A B": false} {
		if isVariableName(text) != want {
			t.Errorf("isVariableName(%q) = %v", text, !want)
		}
	}
}

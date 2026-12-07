package logs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/host"
	"agenttricks/internal/settings"
)

func adapterIDs() []string {
	var ids []string
	for _, a := range Adapters() {
		ids = append(ids, a.ID)
	}
	return ids
}

func TestAdapterIDsMatchTheHarnessesSetting(t *testing.T) {
	spec, ok := settings.Lookup("usage.harnesses")
	if !ok {
		t.Fatal("usage.harnesses is not registered")
	}
	if got := adapterIDs(); !slices.Equal(got, spec.Values) {
		t.Errorf("adapter IDs %v differ from setting values %v", got, spec.Values)
	}
}

// Hooks name a session by the ax
// harness adapter, logs by their own ID, and the two must meet.
func TestEveryHookHostHasItsLogs(t *testing.T) {
	ids := adapterIDs()
	for _, info := range host.List() {
		harness := HarnessOf(info.Name)
		if !slices.Contains(ids, harness) {
			t.Errorf("host %s maps to %q, which no log adapter reads", info.Name, harness)
		} else if back := HostOf(harness); back != info.Name {
			t.Errorf("host %s maps to %s, which maps back to %s", info.Name, harness, back)
		}
	}
	if HarnessOf("vscode") != "copilot" || HostOf("copilot") != "vscode" {
		t.Error("VS Code hooks and Copilot logs do not meet")
	}
}

func TestEveryAdapterIsDescribed(t *testing.T) {
	for _, a := range Adapters() {
		if a.Name == "" || a.Note == "" || len(a.Sources) == 0 || len(a.Subdirs) == 0 || a.ext == "" {
			t.Errorf("%s is missing a description: %+v", a.ID, a)
		}
		readable := a.line != nil || a.whole != nil
		if readable == a.Opaque {
			t.Errorf("%s: Opaque is %v but readable is %v", a.ID, a.Opaque, readable)
		}
		for _, source := range a.Sources {
			if source.URL == "" || source.Checked == "" {
				t.Errorf("%s has an incomplete citation %+v", a.ID, source)
			}
		}
		for _, goos := range []string{"darwin", "linux", "windows"} {
			if len(a.Dirs.For(goos)) == 0 {
				t.Errorf("%s has no data directory on %s", a.ID, goos)
			}
		}
	}
}

func TestDefaultRootsPerPlatform(t *testing.T) {
	home := filepath.Join("h", "me")
	cases := []struct {
		goos, id string
		want     []string
	}{
		{"darwin", "copilot", []string{filepath.Join(home, "Library", "Application Support", "Code")}},
		{"linux", "copilot", []string{filepath.Join(home, ".config", "Code")}},
		{"windows", "copilot", []string{filepath.Join(home, "AppData", "Roaming", "Code")}},
		{"darwin", "zed", []string{filepath.Join(home, "Library", "Application Support", "Zed")}},
		{"linux", "zed", []string{filepath.Join(home, ".local", "share", "zed")}},
		{"windows", "zed", []string{filepath.Join(home, "AppData", "Local", "Zed")}},
		{"linux", "cursor", []string{filepath.Join(home, ".config", "Cursor")}},
		{"linux", "claude", []string{filepath.Join(home, ".claude"), filepath.Join(home, ".config", "claude")}},
		{"windows", "codex", []string{filepath.Join(home, ".codex")}},
		{"freebsd", "pi", []string{filepath.Join(home, ".pi", "agent")}},
	}
	for _, tc := range cases {
		t.Run(tc.goos+"/"+tc.id, func(t *testing.T) {
			o := Options{Home: home, GOOS: tc.goos}
			for _, a := range Adapters() {
				if a.ID == tc.id {
					if got := o.dataDirs(a); !slices.Equal(got, tc.want) {
						t.Errorf("dirs = %v, want %v", got, tc.want)
					}
				}
			}
		})
	}
}

func TestEnvironmentOverridesAndExtraDirs(t *testing.T) {
	e := newEnv(t)
	other := filepath.Join(filepath.Dir(e.home), "other")
	e.vars["PI_CODING_AGENT_DIR"] = filepath.Join(other, "pi")
	e.vars["CLAUDE_CONFIG_DIR"] = filepath.Join(other, "claude")
	e.vars["CODEX_HOME"] = "~/codex-home"
	e.appendJSONL(t, ".pi/agent/sessions/p/ignored.jsonl", piRow("ignored"))
	writeAbs(t, filepath.Join(other, "pi", "sessions", "p", "a.jsonl"), piRow("r1"))
	writeAbs(t, filepath.Join(other, "claude", "projects", "p", "a.jsonl"), claudeRow("m1", 1))
	writeAbs(t, e.path(".config/claude/projects/p/b.jsonl"), claudeRow("m2", 1))
	e.appendJSONL(t, "codex-home/sessions/rollout-a.jsonl", codexCount(5, 5, 0, 1))
	extra := filepath.Join(other, "second-claude")
	writeAbs(t, filepath.Join(extra, "projects", "p", "c.jsonl"), claudeRow("m3", 1))

	opts := e.options(false)
	opts.ExtraDirs = map[string][]string{"claude": {extra}}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	roots := map[string]string{}
	for _, ev := range s.Events() {
		roots[ev.UID+ev.Harness] = ev.Root
	}
	want := map[string]string{
		"r1pi": filepath.Join(other, "pi"), "m1claude": filepath.Join(other, "claude"),
		"m2claude": e.path(".config/claude"), "m3claude": extra, "claudecodex": "",
	}
	for key, root := range want {
		if roots[key] != root {
			t.Errorf("%s root = %q, want %q", key, roots[key], root)
		}
	}
	if _, ok := roots["ignoredpi"]; ok {
		t.Error("the default Pi directory was read despite the override")
	}
	var codex int
	for _, ev := range s.Events() {
		if ev.Harness == "codex" && ev.Root == e.path("codex-home") {
			codex++
		}
	}
	if codex != 1 {
		t.Errorf("codex events under the ~ override: %d", codex)
	}
}

func writeAbs(t *testing.T, path string, row obj) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(ordered(row), '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHarnessFilterReadsOnlyTheNamedHarnesses(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".pi/agent/sessions/p/a.jsonl", piRow("r1"))
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", claudeRow("m1", 1))
	opts := e.options(false)
	opts.Harnesses = []string{"claude"}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	if events := s.Events(); len(events) != 1 || events[0].Harness != "claude" {
		t.Errorf("events = %+v", events)
	}
	if got := len(s.Harnesses()); got != len(Adapters()) {
		t.Errorf("Harnesses lists %d, want every adapter", got)
	}
}

func TestOpaqueHarnessesAreCountedNotRead(t *testing.T) {
	e := newEnv(t)
	e.writeFile(t, ".local/share/opencode/opencode.db", []byte("x"))
	e.writeFile(t, ".local/share/opencode/opencode.db-wal", []byte("x"))
	e.writeFile(t, ".local/share/opencode/log/opencode.log", []byte("x"))
	e.writeFile(t, ".config/Cursor/User/globalStorage/state.vscdb", []byte("x"))
	e.writeFile(t, ".local/share/zed/threads/threads.db", []byte("x"))
	e.writeFile(t, ".hermes/state.db", []byte("x"))
	e.writeFile(t, ".hermes/sessions/saved/a.json", []byte("{}"))
	e.writeFile(t, ".gemini/antigravity-cli/conversations/a.pb", []byte("x"))
	e.writeFile(t, ".gemini/antigravity/conversations/b.pb", []byte("x"))
	s := e.scan(t, false)
	files := map[string]int{}
	for _, h := range s.Harnesses() {
		files[h.ID] = h.Files
		if h.Opaque && h.Files > 0 && h.Requests != 0 {
			t.Errorf("%s: opaque harness has requests", h.ID)
		}
	}
	want := map[string]int{"opencode": 1, "cursor": 1, "zed": 1, "hermes": 1, "antigravity": 2}
	for id, n := range want {
		if files[id] != n {
			t.Errorf("%s files = %d, want %d", id, files[id], n)
		}
	}
	if len(s.Events()) != 0 {
		t.Error("opaque files produced events")
	}
}

func TestHarnessStatusReportsRequestsAndInstallation(t *testing.T) {
	e := newEnv(t)
	e.appendJSONL(t, ".claude/projects/p/a.jsonl", claudeRow("m1", 1), claudeRow("m2", 1))
	opts := e.options(false)
	opts.LookPath = func(name string) (string, error) {
		if name == "codex" {
			return "/bin/codex", nil
		}
		return "", os.ErrNotExist
	}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	byID := map[string]bool{}
	for _, h := range s.Harnesses() {
		byID[h.ID] = h.Installed
		switch h.ID {
		case "claude":
			if h.Files != 1 || h.Requests != 2 || !h.Installed || h.Login == nil || strings.Join(h.Roots, "|") == "" {
				t.Errorf("claude status = %+v", h)
			}
		case "pi":
			if h.Installed || h.Files != 0 {
				t.Errorf("pi status = %+v", h)
			}
		}
	}
	if !byID["codex"] {
		t.Error("codex on PATH is not installed")
	}
}

package login

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// options builds the Options PrepareLaunch gets from the bed, as the
// launcher builds them from the process.
func (b *bed) options() Options {
	return Options{Home: b.home, GOOS: b.m.machine.GOOS, User: "tester", ConfigDir: b.m.configDir, StateDir: b.m.stateDir,
		ShimDir: b.m.shimDir, Project: b.m.project, Store: b.store}
}

// program writes an executable file name into dir and returns its path.
func (b *bed) program(dir, name string) string {
	b.t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		b.t.Fatal(err)
	}
	return path
}

// launch starts the harness with the given environment.
func (b *bed) launch(inv Invocation, environ ...string) (Launch, error) {
	return PrepareLaunch(b.options(), LaunchRequest{Invocation: inv, Args: []string{"--resume", "x"}, Environ: environ, Executable: b.path("ax")})
}

func envValue(environ []string, name string) (string, bool) {
	for _, entry := range environ {
		if key, value, ok := strings.Cut(entry, "="); ok && key == name {
			return value, true
		}
	}
	return "", false
}

func TestParseInvocation(t *testing.T) {
	tests := []struct {
		arg0 string
		want Invocation
		ok   bool
	}{
		{"claude", Invocation{Harness: "claude"}, true},
		{"/home/u/.local/state/ax/shims/claude", Invocation{Harness: "claude"}, true},
		{"codex", Invocation{Harness: "codex"}, true},
		{"pi", Invocation{Harness: "pi"}, true},
		{"claude-work", Invocation{Harness: "claude", Account: "work"}, true},
		{"Codex-Alt.EXE", Invocation{Harness: "codex", Account: "alt"}, true},
		{"pi-my-second", Invocation{Harness: "pi", Account: "my-second"}, true},
		{"claude.exe", Invocation{Harness: "claude"}, true},
		{"ax", Invocation{}, false},
		{"ax.exe", Invocation{}, false},
		{"main.test", Invocation{}, false},
		{"claude-", Invocation{}, false},
		{"claudex", Invocation{}, false},
		{"pipe", Invocation{}, false},
		{"agy", Invocation{}, false}, // Antigravity has no variable to choose an account with
		{"", Invocation{}, false},
	}
	for _, test := range tests {
		got, ok := ParseInvocation(test.arg0)
		if got != test.want || ok != test.ok {
			t.Errorf("ParseInvocation(%q) = %+v, %v; want %+v, %v", test.arg0, got, ok, test.want, test.ok)
		}
	}
}

func TestLaunchFindsTheRealProgramBesideTheLauncherDirectory(t *testing.T) {
	b := newBed(t, "linux")
	real := b.program(b.path("bin"), "claude")
	exe := b.program(b.path("ax-dir"), "ax")
	b.program(b.m.shimDir, "claude") // a launcher: found first on PATH, never started
	path := strings.Join([]string{b.m.shimDir, b.path("empty"), b.path("bin")}, string(os.PathListSeparator))

	got, err := PrepareLaunch(b.options(), LaunchRequest{Invocation: Invocation{Harness: "claude"}, Args: []string{"-p", "hi"}, Environ: []string{"PATH=" + path}, Executable: exe})
	if err != nil {
		t.Fatal(err)
	}
	if got.Binary != real {
		t.Errorf("Binary = %q, want %q", got.Binary, real)
	}
	if want := []string{"claude", "-p", "hi"}; !slices.Equal(got.Argv, want) {
		t.Errorf("Argv = %q, want %q", got.Argv, want)
	}
}

func TestLaunchSkipsALauncherUnderAnotherPathName(t *testing.T) {
	b := newBed(t, "linux")
	exe := b.program(b.path("ax-dir"), "ax")
	alias := b.path("alias")
	if err := os.Symlink(exe, filepath.Join(b.mkdir("alias"), "claude")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	real := b.program(b.path("bin"), "claude")
	path := alias + string(os.PathListSeparator) + b.path("bin") // alias is not the launcher directory by name, only by content

	got, err := PrepareLaunch(b.options(), LaunchRequest{Invocation: Invocation{Harness: "claude"}, Environ: []string{"PATH=" + path}, Executable: exe})
	if err != nil || got.Binary != real {
		t.Fatalf("Binary = %q, %v; want %q, the program that is not ax", got.Binary, err, real)
	}
}

func (b *bed) mkdir(rel string) string {
	b.t.Helper()
	if err := os.MkdirAll(b.path(rel), 0o700); err != nil {
		b.t.Fatal(err)
	}
	return b.path(rel)
}

func TestLaunchRecursionIsGuarded(t *testing.T) {
	b := newBed(t, "linux")
	exe := b.program(b.path("ax-dir"), "ax")
	b.program(b.path("elsewhere"), "claude")
	t.Run("a path with only launchers is a missing program, not a loop", func(t *testing.T) {
		alias := b.mkdir("alias")
		if err := os.Symlink(exe, filepath.Join(alias, "claude")); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		_, err := PrepareLaunch(b.options(), LaunchRequest{Invocation: Invocation{Harness: "claude"}, Environ: []string{"PATH=" + alias}, Executable: exe})
		shaped(t, err, "claude is not installed", "ax doctor")
	})
	t.Run("the depth counter counts up and stops a loop", func(t *testing.T) {
		path := "PATH=" + b.path("elsewhere")
		got, err := b.launch(Invocation{Harness: "claude"}, path, DepthVariable+"=3")
		if depth, _ := envValue(got.Env, DepthVariable); err != nil || depth != "4" {
			t.Errorf("depth = %q, %v; want 4", depth, err)
		}
		_, err = b.launch(Invocation{Harness: "claude"}, path, DepthVariable+"=8")
		shaped(t, err, "launched itself 8 times", "ax account status")
		got, err = b.launch(Invocation{Harness: "claude"}, path, DepthVariable+"=junk")
		if depth, _ := envValue(got.Env, DepthVariable); err != nil || depth != "1" {
			t.Errorf("a damaged counter gave depth %q, %v; want it to restart at 1", depth, err)
		}
	})
}

func TestLaunchWithoutTheProgramSaysSo(t *testing.T) {
	b := newBed(t, "linux")
	_, err := b.launch(Invocation{Harness: "codex"}, "PATH="+b.path("nothing"))
	shaped(t, err, "codex is not installed or not on PATH", "ax doctor")
}

func TestLaunchEnvironment(t *testing.T) {
	const variable = "CLAUDE_CONFIG_DIR"
	ctx := context.Background()
	b := newBed(t, "linux")
	b.program(b.path("bin"), "claude")
	b.add("claude", "work")
	b.add("claude", "home")
	path := "PATH=" + b.path("bin")
	work, home := b.path(".claude-work"), b.path(".claude-home")

	tests := []struct {
		name    string
		prepare func()
		inv     Invocation
		environ []string
		want    string // the variable in the child; "-" means unset
	}{
		{"the default account unsets the variable", func() {}, Invocation{Harness: "claude"}, []string{path}, "-"},
		{"a variable the user set passes through untouched", func() {}, Invocation{Harness: "claude"}, []string{path, variable + "=/their/dir"}, "/their/dir"},
		{"the global choice sets its directory", func() { b.use(ctx, "work", ScopeGlobal) }, Invocation{Harness: "claude"}, []string{path}, work},
		{"a passed-through variable beats the global choice", func() {}, Invocation{Harness: "claude"}, []string{path, variable + "=/their/dir"}, "/their/dir"},
		{"the shell variable beats the global choice", func() {}, Invocation{Harness: "claude"}, []string{path, ShellVariable("claude") + "=home"}, home},
		{"a nickname launcher forces its account", func() {}, Invocation{Harness: "claude", Account: "home"}, []string{path}, home},
		{"a nickname launcher beats an inherited directory", func() {}, Invocation{Harness: "claude", Account: "home"}, []string{path, variable + "=" + work}, home},
		{"a nickname launcher beats the shell variable", func() {}, Invocation{Harness: "claude", Account: "work"}, []string{path, ShellVariable("claude") + "=home"}, work},
		{"the default account forced by name unsets an inherited directory", func() {}, Invocation{Harness: "claude", Account: "default"}, []string{path, variable + "=" + work}, "-"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.prepare()
			got, err := b.launch(test.inv, test.environ...)
			if err != nil {
				t.Fatal(err)
			}
			value, set := envValue(got.Env, variable)
			if test.want == "-" && set || test.want != "-" && value != test.want {
				t.Errorf("%s = %q (set %v), want %q", variable, value, set, test.want)
			}
			if kept, ok := envValue(got.Env, "PATH"); !ok || kept != b.path("bin") {
				t.Errorf("the rest of the environment changed: PATH = %q", kept)
			}
			if count := strings.Count(strings.Join(got.Env, "\n"), variable+"="); count > 1 {
				t.Errorf("%s appears %d times", variable, count)
			}
		})
	}
}

func (b *bed) use(ctx context.Context, name string, scope Scope) {
	b.t.Helper()
	if _, err := b.m.Use(ctx, "claude", name, scope); err != nil {
		b.t.Fatal(err)
	}
}

func TestLaunchUnknownNicknameIsAnErrorNotTheDefault(t *testing.T) {
	b := newBed(t, "linux")
	b.program(b.path("bin"), "claude")
	b.add("claude", "work")
	_, err := b.launch(Invocation{Harness: "claude", Account: "wrok"}, "PATH="+b.path("bin"))
	shaped(t, err, `unknown Claude Code account "wrok"`, "ax account use claude work")
}

func TestLaunchStartsWhenTheRegistryIsUnreadable(t *testing.T) {
	b := newBed(t, "linux")
	real := b.program(b.path("bin"), "claude")
	b.write("config/accounts.json", "{not json")
	got, err := b.launch(Invocation{Harness: "claude"}, "PATH="+b.path("bin"), "CLAUDE_CONFIG_DIR=/their/dir")
	if err != nil || got.Binary != real {
		t.Fatalf("launch = %+v, %v; the harness must start", got, err)
	}
	if value, _ := envValue(got.Env, "CLAUDE_CONFIG_DIR"); value != "/their/dir" {
		t.Errorf("the environment changed: %q", value)
	}
}

func TestLaunchOnWindowsTriesTheProgramExtensionsAndIgnoresCase(t *testing.T) {
	b := newBed(t, "windows")
	real := b.program(b.path("bin"), "pi.cmd")
	environ := []string{"Path=" + b.path("bin"), "PATH_NOT=x", "PATHEXT=.COM;.EXE;.CMD", "pi_coding_agent_dir=/theirs"}
	got, err := PrepareLaunch(b.options(), LaunchRequest{Invocation: Invocation{Harness: "pi"}, Environ: environ, Executable: b.path("ax.exe")})
	// Windows names variables without regard to case, so Path is PATH here.
	if err != nil || got.Binary != real {
		t.Fatalf("Binary = %q, %v; want %q found through PATHEXT", got.Binary, err, real)
	}
	if _, kept := envValue(got.Env, "pi_coding_agent_dir"); !kept {
		t.Errorf("a variable the user set under another case was removed: %q", got.Env)
	}
}

func TestEnvironmentChangeIgnoresCaseOnlyOnWindows(t *testing.T) {
	list := []string{"Claude_Config_Dir=/a", "KEEP=1"}
	if got := (environment{list: list, goos: "windows"}).change(nil, []string{"CLAUDE_CONFIG_DIR"}); !slices.Equal(got, []string{"KEEP=1"}) {
		t.Errorf("windows: %q", got)
	}
	if got := (environment{list: list, goos: "linux"}).change(nil, []string{"CLAUDE_CONFIG_DIR"}); !slices.Equal(got, list) {
		t.Errorf("linux: %q", got)
	}
}

// BenchmarkLaunchDecision is the budget of a launcher: under 5 ms from the
// start of the decision to the program to start (R17, "Launch").
func BenchmarkLaunchDecision(b *testing.B) {
	bench := newBed(b, "linux")
	bench.program(bench.path("bin"), "claude")
	bench.add("claude", "work")
	bench.add("claude", "home")
	bench.use(context.Background(), "work", ScopeGlobal)
	dirs := []string{bench.m.shimDir}
	for i := range 20 {
		dirs = append(dirs, bench.path("path"+string(rune('a'+i))))
	}
	dirs = append(dirs, bench.path("bin"))
	environ := append(os.Environ(), "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
	req := LaunchRequest{Invocation: Invocation{Harness: "claude"}, Args: []string{"--resume"}, Environ: environ, Executable: bench.path("ax")}
	options := bench.options()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PrepareLaunch(options, req); err != nil {
			b.Fatal(err)
		}
	}
}

func TestLaunchDecisionStaysUnderFiveMilliseconds(t *testing.T) {
	result := testing.Benchmark(BenchmarkLaunchDecision)
	if perLaunch := result.NsPerOp(); perLaunch > 5_000_000 {
		t.Errorf("a launch decision takes %.2f ms, over the 5 ms budget", float64(perLaunch)/1e6)
	}
}

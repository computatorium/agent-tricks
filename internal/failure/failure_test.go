package failure

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"agenttricks/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// R14 pins one wording for each condition every command shares.
func TestSharedConditionsHaveOneShape(t *testing.T) {
	missing := &fs.PathError{Op: "open", Path: "/tmp/x.toml", Err: fs.ErrNotExist}
	tests := []struct {
		name   string
		err    error
		lines  []string
		status int
	}{
		{"unknown command, near", UnknownCommand("pln", []string{"plan", "run"}),
			[]string{`ax: unknown command "pln": no command, alias, shape or guide has that name`, "hint: ax plan is the nearest name; ax help lists them all"}, StatusMisused},
		{"unknown command, far", UnknownCommand("zzzzzz", []string{"plan", "run"}),
			[]string{`ax: unknown command "zzzzzz": no command, alias, shape or guide has that name`, "hint: ax help"}, StatusMisused},
		{"unknown subcommand", UnknownSubcommand("models", "ladr", []string{"ladder", "list"}),
			[]string{`ax: unknown subcommand "ladr" of ax models: it has ladder, list`, "hint: ax models ladder"}, StatusMisused},
		{"unknown option", UnknownOption("plan", "mdoe", []string{"mode", "model"}),
			[]string{"ax: unknown option --mdoe for ax plan: the command does not take it", "hint: --mode is the nearest option; ax help plan lists them all"}, StatusMisused},
		{"unknown value lists the valid ones", UnknownValue("output mode", "fancy", []string{"auto", "rich", "plain", "json"}),
			[]string{`ax: unknown output mode "fancy": the values are auto, rich, plain, json`}, StatusMisused},
		{"unknown value, near", UnknownValue("output mode", "plian", []string{"auto", "rich", "plain", "json"}),
			[]string{`ax: unknown output mode "plian": the values are auto, rich, plain, json`, "hint: plain"}, StatusMisused},
		{"missing value", MissingValue("timeout", "DURATION"),
			[]string{"ax: missing value for --timeout: it takes DURATION", "hint: --timeout DURATION"}, StatusMisused},
		{"missing argument", WrongArguments("resume", "resume RUN [--timeout 10m]"),
			[]string{"ax: cannot run ax resume: the arguments do not fit its syntax", "hint: ax resume RUN [--timeout 10m]"}, StatusMisused},
		{"unsupported platform names the ones that work", Unsupported("keep the computer awake", "plan9", "darwin", "linux", "windows"),
			[]string{"ax: cannot keep the computer awake: it works on macOS, Linux and Windows, not on plan9"}, StatusFailed},
		{"missing tool names it and how to get it", MissingTool("read this PDF", "pdftotext", "install poppler"),
			[]string{"ax: cannot read this PDF: pdftotext is not installed or not on PATH", "hint: install poppler"}, StatusFailed},
		{"file missing", File("read the settings", "/tmp/x.toml", missing),
			[]string{"ax: cannot read the settings: /tmp/x.toml does not exist"}, StatusFailed},
		{"file unreadable", File("read the settings", "/tmp/x.toml", &fs.PathError{Op: "open", Path: "/tmp/x.toml", Err: fs.ErrPermission}),
			[]string{"ax: cannot read the settings: no permission for /tmp/x.toml"}, StatusFailed},
		{"not a git repository", NotGitRepository("give each writer its own checkout", "/work"),
			[]string{"ax: cannot give each writer its own checkout: /work is not a git repository", "hint: git init && git add -A && git commit -m start, or add --read-only"}, StatusFailed},
		{"harness not installed", NotInstalled("Codex", "codex"),
			[]string{"ax: cannot use Codex: codex is not installed or not on PATH", "hint: ax doctor"}, StatusFailed},
		{"feature switched off", SwitchedOff("awake on", "awake.on"),
			[]string{"ax: cannot run ax awake on: awake.on is disabled", "hint: ax enable awake.on"}, StatusFailed},
		{"network unavailable", Network("ask the account", "api.example.com", errors.New("dial"), "--offline"),
			[]string{"ax: cannot ask the account: the network is unavailable (no answer from api.example.com)", "hint: check the connection, or add --offline"}, StatusFailed},
	}
	first := regexp.MustCompile(`^ax: [^:]+: .+[^.:]$`)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lines := Lines(test.err)
			if strings.Join(lines, "\n") != strings.Join(test.lines, "\n") {
				t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(test.lines, "\n"))
			}
			if !first.MatchString(lines[0]) {
				t.Errorf("first line is not `ax: <what failed>: <cause>`: %s", lines[0])
			}
			if got := Status(test.err); got != test.status {
				t.Errorf("status %d, want %d", got, test.status)
			}
		})
	}
	if !errors.Is(Unsupported("x", "plan9"), errors.ErrUnsupported) {
		t.Error("an unsupported platform does not wrap errors.ErrUnsupported")
	}
}

// An error with no shape of its own is named after what was being done, and
// system errors inside it are put into words: never a bare system error.
func TestDuringShapesPlainAndSystemErrors(t *testing.T) {
	_, notExist := os.Open(filepath.Join(t.TempDir(), "missing.json"))
	tests := []struct {
		name string
		err  error
		want []string // substrings of the rendered text
		not  []string
	}{
		{"plain", errors.New("the plan has no leads"), []string{"ax: ax plan failed: the plan has no leads"}, nil},
		{"missing file", fmt.Errorf("read languages: %w", notExist), []string{"ax: ax plan failed: read languages: ", "missing.json does not exist"}, []string{"no such file", "open "}},
		{"missing program", fmt.Errorf("start git: %w", &exec.Error{Name: "git", Err: exec.ErrNotFound}), []string{"start git: git is not installed or not on PATH"}, []string{"executable file not found"}},
		{"deadline", fmt.Errorf("ask the harness: %w", context.DeadlineExceeded), []string{"ask the harness: it took too long and was stopped"}, []string{"context deadline exceeded"}},
		{"no network", fmt.Errorf("fetch prices: %w", &net.DNSError{Name: "models.dev", Err: "no such host", IsNotFound: true}), []string{"the network is unavailable (cannot find models.dev)", "hint: check the connection"}, []string{"no such host"}},
	}
	for _, test := range tests {
		said := strings.Join(Lines(During("ax plan", test.err)), "\n")
		for _, want := range test.want {
			if !strings.Contains(said, want) {
				t.Errorf("%s: %q lacks %q", test.name, said, want)
			}
		}
		for _, not := range test.not {
			if strings.Contains(said, not) {
				t.Errorf("%s: %q still holds the system text %q", test.name, said, not)
			}
		}
	}
	shaped := UnknownCommand("pln", []string{"plan"})
	if During("ax pln", shaped) != error(shaped) {
		t.Error("During rewrote an error that already had its shape")
	}
	if During("ax plan", nil) != nil || Status(nil) != StatusOK || len(Lines(nil)) != 0 {
		t.Error("no error must stay no error")
	}
}

// Several failures are each reported, and one misuse among them decides the
// exit status.
func TestJoinedErrorsAreEachReported(t *testing.T) {
	err := errors.Join(errors.New("codex: skill is modified"), UnknownValue("channel", "x", []string{"in", "out"}), nil)
	lines := Lines(err)
	if len(lines) != 2 || lines[0] != "ax: codex: skill is modified" || !strings.HasPrefix(lines[1], `ax: unknown channel "x"`) {
		t.Errorf("lines = %q", lines)
	}
	if Status(err) != StatusMisused {
		t.Errorf("status = %d", Status(err))
	}
	wrapped := fmt.Errorf("codex: %w", SwitchedOff("install codex", "install.codex"))
	if lines := Lines(wrapped); len(lines) != 2 || lines[0] != "ax: codex: cannot run ax install codex: install.codex is disabled" || lines[1] != "hint: ax enable install.codex" {
		t.Errorf("a wrapped failure lost its words or its hint: %q", lines)
	}
}

func TestNearest(t *testing.T) {
	names := []string{"plan", "research", "reset", "run"}
	for word, want := range map[string]string{"pln": "plan", "reserch": "research", " PLAN ": "plan", "res": "research", "zzzzzz": "", "": ""} {
		if got := Nearest(word, names); got != want {
			t.Errorf("Nearest(%q) = %q, want %q", word, got, want)
		}
	}
}

package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPrepareRejectsUnsupportedAndInvalidRequests(t *testing.T) {
	tests := []Request{
		{Host: "unknown", Prompt: "test"},
		{Host: "pi", Prompt: "test"},
		{Host: "codex", Dir: filepath.Join(t.TempDir(), "missing"), Prompt: "test"},
		{Host: "codex", Model: "--help", Prompt: "test"},
	}
	for _, req := range tests {
		if _, err := Prepare(req); err == nil {
			t.Errorf("prepared invalid request %+v", req)
		}
	}
}

const fakeCodexEmptyMCPList = `if [ "$1" = mcp ]; then printf '[]\n'; exit 0; fi` + "\n"

func TestRunPreservesLiteralPromptAndWorkingDirectory(t *testing.T) {
	installFakeCodex(t, fakeCodexEmptyMCPList+`/bin/cat > "request.txt"
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"final"}}' '{"type":"turn.completed"}'
printf '%s\n' 'diagnostic' >&2`)
	dir := filepath.Join(t.TempDir(), "work space")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const task = "--option \"quote\" '$(touch injected)' & `date`\nsecond line\n"
	req := Request{Host: "codex", Dir: dir, Prompt: task, ReadOnly: true}
	inv, err := Prepare(req)
	if err != nil || inv.Stdin != task {
		t.Fatalf("prepare = %+v, %v", inv.Args, err)
	}
	if _, err := json.Marshal(inv); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if err := Run(ctx, req, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "final\n" || stderr.String() != "diagnostic\n" {
		t.Fatalf("stdout %q and stderr %q", &stdout, &stderr)
	}
	if result, err := os.ReadFile(filepath.Join(dir, "request.txt")); err != nil || string(result) != task {
		t.Fatalf("host task = %q, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "injected")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("injected file stat = %v", err)
	}
}

func TestRunKeepsInvocationEnvironmentPrivateAndProcessScoped(t *testing.T) {
	installFakeCodex(t, `printf '%s\n' "$AX_NATIVE_TEST" "$PWD"`)
	t.Setenv("AX_NATIVE_TEST", "parent-value")
	dir := filepath.Join(t.TempDir(), "native workspace")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for i, a := range adapters {
		if a.Name != "codex" {
			continue
		}
		t.Cleanup(func() { adapters[i] = a })
		adapters[i].preflight, adapters[i].restrict = nil, nil
		adapters[i].build = func(Request) (Invocation, error) {
			return Invocation{Env: []string{"AX_NATIVE_TEST=child-value"}}, nil
		}
		break
	}
	starts := 0
	req := Request{Host: "codex", Prompt: "test", Dir: dir, OnStart: func() { starts++ }}
	inv, err := Prepare(req)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := json.Marshal(inv); err != nil || bytes.Contains(data, []byte("child-value")) {
		t.Fatalf("serialized invocation = %s, %v", data, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := Run(ctx, req, &out, nil); err != nil {
		t.Fatal(err)
	}
	if starts != 1 {
		t.Fatalf("host start callbacks = %d, want 1", starts)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 2 || lines[0] != "child-value" {
		t.Fatalf("child environment = %q", out.String())
	}
	actual, err := filepath.EvalSymlinks(lines[1])
	expected, dirErr := filepath.EvalSymlinks(dir)
	if err != nil || dirErr != nil || actual != expected || os.Getenv("AX_NATIVE_TEST") != "parent-value" {
		t.Fatalf("PWD = %q, %v, want %q, %v or parent env changed", actual, err, expected, dirErr)
	}
}

func TestRunSurfacesProtocolAndProcessErrors(t *testing.T) {
	installFakeCodex(t, fakeCodexEmptyMCPList+`printf '%s\n' 'malformed event'
/bin/dd if=/dev/zero bs=65536 count=16 2>/dev/null
exit 19`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := Run(ctx, Request{Host: "codex", Prompt: "test"}, nil, nil)
	// A protocol error stops the child instead of letting it run on, so the exit status
	// is either the child's own 19 or the kill.
	var status *exec.ExitError
	if !errors.As(err, &status) || !strings.Contains(err.Error(), "decode Codex event") {
		t.Fatalf("run = %v", err)
	}
}

func installFakeCodex(t *testing.T, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	bin := filepath.Join(t.TempDir(), "host bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestLiveHost(t *testing.T) {
	host, model := os.Getenv("AX_LIVE_HOST"), os.Getenv("AX_LIVE_MODEL")
	if host == "" {
		t.Skip("set AX_LIVE_HOST and AX_LIVE_MODEL to run an actual host request")
	}
	if model == "" {
		t.Fatal("set AX_LIVE_MODEL to an exact model ID")
	}
	dir := filepath.Join(t.TempDir(), "work space")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "git", "init", "--quiet", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, output)
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	sentinel := "ax-" + hex.EncodeToString(random[:])
	const file = "sentinel content.txt"
	writeTestFile(t, filepath.Join(dir, file), sentinel+"\n")
	var stdout, stderr bytes.Buffer
	var usage Usage
	err := Run(ctx, Request{
		Host: host, Model: model, Effort: os.Getenv("AX_LIVE_EFFORT"), Provider: os.Getenv("AX_LIVE_PROVIDER"),
		Dir: dir, ReadOnly: true, OnUsage: func(report Usage) { usage = report },
		Prompt: fmt.Sprintf("Read the file %q in the current directory and return only the exact text in that file, with no formatting or explanation.", file),
	}, &stdout, &stderr)
	if err != nil || strings.TrimSpace(stdout.String()) != sentinel {
		t.Fatalf("host returned %q, error %v, stderr %q", &stdout, err, &stderr)
	}
	counters, err := json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %s confirmed the sentinel, usage %s", host, model, counters)
}

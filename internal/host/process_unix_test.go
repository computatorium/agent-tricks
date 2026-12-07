//go:build unix

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRunCancelsUnixProcessGroup(t *testing.T) {
	t.Run("leader running", func(t *testing.T) { testUnixCancellation(t, fakeCodexEmptyMCPList, false) })
	t.Run("leader exited", func(t *testing.T) { testUnixCancellation(t, fakeCodexEmptyMCPList, true) })
	t.Run("preflight leader exited", func(t *testing.T) { testUnixCancellation(t, "printf '[]\\n'\n", true) })
}

func testUnixCancellation(t *testing.T, preamble string, leaderExits bool) {
	t.Helper()
	shellExit := "wait"
	if leaderExits {
		shellExit = "exit 0"
	}
	installFakeCodex(t, preamble+`( /bin/sleep 0.5; printf leaked > leaked.txt ) &
printf '%s\n' "$$" > ready.txt
`+shellExit)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		finished <- Run(ctx, Request{Host: "codex", Dir: dir, Prompt: "test"}, nil, nil)
	}()
	for {
		data, _ := os.ReadFile(filepath.Join(dir, "ready.txt"))
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err == nil && (!leaderExits || errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)) {
			break
		}
		select {
		case err := <-finished:
			t.Fatalf("host exited before cancellation: %v", err)
		case <-ctx.Done():
			t.Fatal("host did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("host waited for a canceled process")
	}
	time.Sleep(550 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "leaked.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("descendant survived cancellation: %v", err)
	}
}

func TestCursorRejectsFIFOConfigBeforeDeadline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", dir)
	if err := unix.Mkfifo(filepath.Join(dir, "cli-config.json"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := restrictCursor(ctx, "unused", Request{}, Invocation{})
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("configuration error = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("configuration load blocked")
	}
}

func TestCursorOverlayIsAbsoluteForInventoryAndRun(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	t.Setenv("TMPDIR", "relative-temp")
	t.Setenv("CURSOR_CONFIG_DIR", "user-config")
	t.Setenv("CURSOR_API_ENDPOINT", "")
	work := filepath.Join(base, "working directory")
	for _, dir := range []string{"relative-temp", filepath.Join(work, "user-config")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(work, "user-config", "cli-config.json"), `{"permissions":{"deny":["Read(local-only)"]}}`)
	bin := filepath.Join(base, "cursor-package")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(bin, "package.json"), `{"name":"@anysphere/agent-cli-runtime"}`)
	writeTestFile(t, filepath.Join(bin, "cursor-agent-sea"), "fixture")
	script := `#!/bin/sh
case "$CURSOR_CONFIG_DIR" in /*) ;; *) exit 13 ;; esac
config="$CURSOR_CONFIG_DIR/cli-config.json"
grep -Fq 'Mcp(*:*)' "$config" || exit 14
grep -Fq 'Read(local-only)' "$config" || exit 15
if [ "$1" = "models" ]; then
    printf '%s\n' "$CURSOR_CONFIG_DIR" > inventory-overlay
    printf '%s\n' 'Available models' 'model-id - Model Label'
else
    printf '%s\n' "$CURSOR_CONFIG_DIR" > main-overlay
    /bin/cat > received-prompt
    printf '%s\n' '{"type":"system","subtype":"init","session_id":"fixture","model":"Model Label"}' '{"type":"result","subtype":"success","session_id":"fixture","is_error":false,"result":"ok"}'
fi
`
	if err := os.WriteFile(filepath.Join(bin, "cursor-agent"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	req := Request{Host: "cursor", ReadOnly: true, Model: "model-id", Dir: work, Prompt: "lead evidence\n" + strings.Repeat("αβγ", 25_000)}
	var output strings.Builder
	if err := Run(t.Context(), req, &output, nil); err != nil || output.String() != "ok\n" {
		t.Fatalf("Cursor output = %q, %v", output.String(), err)
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(work, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	inventory := strings.TrimSpace(read("inventory-overlay"))
	if main := strings.TrimSpace(read("main-overlay")); main != inventory || !filepath.IsAbs(main) {
		t.Fatalf("overlay paths: inventory %q, main %q", inventory, main)
	}
	if _, err := os.Stat(inventory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("overlay remains after run: %v", err)
	}
	if prompt := read("received-prompt"); prompt != req.Prompt {
		t.Fatalf("received %d bytes, want %d matching bytes", len(prompt), len(req.Prompt))
	}
}

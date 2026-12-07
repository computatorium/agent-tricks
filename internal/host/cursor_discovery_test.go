package host

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestCursorCLIUsesPackagedProductWithoutRunningGenericAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix Cursor package and symlinks")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	fake := t.TempDir()
	t.Setenv("PATH", fake)
	marker := filepath.Join(fake, "executed")
	if err := os.WriteFile(filepath.Join(fake, "agent"), []byte("#!/bin/sh\n: > \"${AX_CURSOR_MARKER}\"\nprintf 'Cursor Agent\\n'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AX_CURSOR_MARKER", marker)
	if path, err := Executable("cursor"); !errors.Is(err, exec.ErrNotFound) || path != "" {
		t.Fatalf("generic agent discovery = %q, %v", path, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("generic candidate executed during discovery: %v", err)
	}
	bin := filepath.Join(home, ".local", "bin")
	version := filepath.Join(home, ".local", "share", "cursor-agent", "versions", "2026.11.13-test")
	for _, dir := range []string{bin, version} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	native := filepath.Join(version, "cursor-agent")
	if err := os.WriteFile(native, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(native, filepath.Join(bin, "agent")); err != nil {
		t.Fatal(err)
	}
	if path, err := Executable("cursor"); !errors.Is(err, exec.ErrNotFound) || path != "" {
		t.Fatalf("package without product companion = %q, %v", path, err)
	}
	writeTestFile(t, filepath.Join(version, "cursor-agent-sea"), "test companion")
	writeTestFile(t, filepath.Join(version, "package.json"), `{"name":"@anysphere/agent-cli-runtime"}`)
	resolved, err := filepath.EvalSymlinks(native)
	if err != nil {
		t.Fatal(err)
	}
	if path, err := Executable("cursor"); err != nil || path != resolved {
		t.Fatalf("packaged agent discovery = %q, %v, want %q", path, err, resolved)
	}
	status, err := Probe("cursor")
	if err != nil || !status.Present || !status.Available || status.Path != resolved {
		t.Fatalf("CLI probe = %+v, %v", status, err)
	}
}

func TestCursorDesktopProductIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "product.json")
	writeTestFile(t, path, `{"applicationName":"code","darwinBundleIdentifier":"com.todesktop.230313mzl4w4u92"}`)
	if cursorDesktopProduct(path, "darwin") {
		t.Fatal("non-Cursor application accepted")
	}
	writeTestFile(t, path, `{"applicationName":"cursor","darwinBundleIdentifier":"com.todesktop.230313mzl4w4u92","win32AppUserModelId":"Anysphere.Cursor","linuxIconName":"co.anysphere.cursor"}`)
	for _, goos := range []string{"darwin", "windows", "linux"} {
		if !cursorDesktopProduct(path, goos) {
			t.Errorf("Cursor product was not identified for %s", goos)
		}
	}
}

func TestCursorWindowsLaunchUsesVerifiedNodePackageAndLiteralArgs(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "cursor-agent.cmd"), "unused launcher")
	for _, version := range []string{"2026.9.1-aa11", "2026.11.2-bb22", "2026.11.2-09-00-00-aaaa", "2026.11.2-18-00-00-0000", "2026.11.2-99-00-00-0000", "2026.11.13-cc33", "2026.11.15-dd44.new"} {
		dir := filepath.Join(root, "versions", version)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "node.exe"), []byte("fixture"), 0755); err != nil {
			t.Fatal(err)
		}
		metadata := `{"name":"@anysphere/agent-cli-runtime"}`
		if version == "2026.11.13-cc33" {
			metadata = `{"name":"other-agent"}`
		}
		writeTestFile(t, filepath.Join(dir, "package.json"), metadata)
		writeTestFile(t, filepath.Join(dir, "index.js"), "fixture")
	}
	dir := filepath.Join(root, "versions", "2026.11.2-18-00-00-0000")
	resolved, err := filepath.EvalSymlinks(filepath.Join(dir, "node.exe"))
	if err != nil {
		t.Fatal(err)
	}
	binary := cursorCLIIn([]string{root}, "windows")
	if binary != resolved {
		t.Fatalf("Windows Cursor executable = %q, want %q", binary, resolved)
	}
	args := []string{"--print", "--", "literal %PATH% & | < > \"quotes\""}
	want := append([]string{filepath.Join(filepath.Dir(binary), "index.js")}, args...)
	if got := CommandArgs("cursor", binary, args); !slices.Equal(got, want) {
		t.Fatalf("Windows Cursor argv = %q, want %q", got, want)
	}
}

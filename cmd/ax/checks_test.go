package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIPreflightRejectsCompoundAcceptanceChecks(t *testing.T) {
	isolate(t)
	state := filepath.Join(t.TempDir(), "unused-state")
	t.Setenv("AX_STATE_DIR", state)
	const compound = "/usr/bin/true && /usr/bin/false"
	for _, initial := range [][]string{{"plan"}, {"expand"}, {"run", "--dry-run"}, {"run"}} {
		args := append(initial, "_", "build", "--project", t.TempDir(), "--check", compound, "--", "inspect fixture")
		var output bytes.Buffer
		err := runCLI(t.Context(), args, &output, &output)
		if err == nil || !strings.Contains(said(err), "repeated --check") ||
			!strings.Contains(said(err), "JSON argv array") || output.Len() != 0 {
			t.Fatalf("ax %s output %q and returned %v", strings.Join(initial, " "), &output, err)
		}
	}
}

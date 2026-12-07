package main

import (
	"strings"
	"testing"
)

func TestHarnessShowExplainsUnavailableWorkers(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "harness", "show", "zed")
	if !strings.Contains(out, "Zed has no documented headless agent command") || strings.Contains(out, "returns a patch") {
		t.Fatalf("harness show zed = %q", out)
	}
}

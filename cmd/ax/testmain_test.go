package main

import (
	"os"
	"testing"

	"agenttricks/internal/host"
	"agenttricks/internal/testenv"
)

var buildEnv []string

// TestMain confines the tests to a temporary directory. A test run inside a
// harness must also not see that harness's session markers.
func TestMain(m *testing.M) {
	buildEnv = testenv.GoBuildEnv()
	testenv.Main(m, func() {
		for _, info := range host.List() {
			for _, name := range info.SessionEnv {
				os.Unsetenv(name)
			}
		}
	})
}

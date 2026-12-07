package main

import (
	"testing"

	"agenttricks/internal/testenv"
)

var buildEnv []string

// TestMain confines the tests to a temporary directory. A setup binary that a
// test runs again inherits the same directory.
func TestMain(m *testing.M) {
	buildEnv = testenv.GoBuildEnv()
	testenv.Main(m)
}

package research

import (
	"testing"

	"agenttricks/internal/testenv"
)

// TestMain confines the tests to a temporary directory; a test subprocess
// inherits it.
func TestMain(m *testing.M) { testenv.Main(m) }

// resetOriginGates empties the process-wide origin gates now and when the test
// ends, so one test's pacing never delays or blocks another's.
func resetOriginGates(t *testing.T) {
	t.Helper()
	originGates.Clear()
	t.Cleanup(originGates.Clear)
}

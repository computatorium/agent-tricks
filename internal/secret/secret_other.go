//go:build !darwin && !linux && !windows

package secret

import (
	"runtime"

	"agenttricks/internal/failure"
)

// System reports that this system has no secure store ax can use.
func System(Runner) (Store, error) {
	return nil, failure.Unsupported("keep a login in the secure store", runtime.GOOS, "darwin", "linux", "windows")
}

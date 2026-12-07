//go:build !darwin && !linux && !windows

package awake

import "runtime"

// currentPlatform names this system as it is; Acquire refuses it with an
// error wrapping errors.ErrUnsupported rather than guessing at Linux commands.
func currentPlatform() Platform { return Platform(runtime.GOOS) }

//go:build !windows

package login

import (
	"runtime"

	"agenttricks/internal/failure"
)

// junction reports that directory junctions are unsupported on this platform.
func junction(string, string) error {
	return failure.Unsupported("make a directory junction", runtime.GOOS, "windows")
}

func matchesLinkKind(l Link) bool { return l.Kind == LinkSymlink }

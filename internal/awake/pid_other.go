//go:build !unix && !windows

package awake

// processAlive cannot tell here, so an owner tied to a pid lives until its
// Until time or an explicit release.
func processAlive(pid int) bool { return pid > 0 }

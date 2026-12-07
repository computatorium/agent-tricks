//go:build !windows

package notify

// terminalPath is the controlling terminal; a hook's stdout is a pipe.
const terminalPath = "/dev/tty"

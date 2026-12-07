//go:build !unix && !windows

package ui

import "os"

// queryTerminal cannot tell on a platform without a terminal API, so the
// reader is treated as a pipe and gets plain output.
func queryTerminal(*os.File) terminalInfo { return terminalInfo{} }

// Restore undoes terminal changes made while detecting; there are none here.
func Restore() {}

//go:build windows

package login

import "os"

// makeShim hard-links path to the ax program: Windows symbolic links need
// rights most users lack, and a hard link starts the very same program.
func makeShim(exe, path string) error { return os.Link(exe, path) }

// shimCurrent reports whether path is a hard link of exe.
func shimCurrent(exe, path string) bool {
	want, err := os.Stat(exe)
	if err != nil {
		return false
	}
	have, err := os.Stat(path)
	return err == nil && os.SameFile(want, have)
}

// runnable reports whether info is a file Windows would start.
func runnable(info os.FileInfo) bool { return info.Mode().IsRegular() }

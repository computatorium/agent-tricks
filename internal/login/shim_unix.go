//go:build unix

package login

import "os"

// makeShim links path to the ax program with one absolute symbolic link.
func makeShim(exe, path string) error { return os.Symlink(exe, path) }

// shimCurrent reports whether path links to exe.
func shimCurrent(exe, path string) bool {
	target, err := os.Readlink(path)
	if err != nil || target != exe {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// runnable reports whether info is a file a shell would start.
func runnable(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

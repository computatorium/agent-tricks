//go:build !unix

package host

import "os"

func openCursorConfig(path string) (*os.File, error) {
	return os.Open(path)
}

package hook

import "io"

// newBlockedReader returns a reader that never produces data.
func newBlockedReader() (io.Reader, func()) {
	pr, pw := io.Pipe()
	return pr, func() { pw.Close() }
}

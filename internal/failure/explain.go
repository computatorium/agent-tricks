package failure

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os/exec"
	"strings"
)

// Explain is err's text with the system errors inside it put into words: a
// path error says which file and what is wrong with it, a missing program is
// named, a deadline is "took too long". No message is a bare system error.
func Explain(err error) string {
	text := err.Error()
	var path *fs.PathError
	if errors.As(err, &path) {
		text = strings.Replace(text, path.Error(), pathProblem(path), 1)
	}
	var missing *exec.Error
	if errors.As(err, &missing) && errors.Is(missing.Err, exec.ErrNotFound) {
		text = strings.Replace(text, missing.Error(), missing.Name+" is not installed or not on PATH", 1)
	}
	var lookup *net.DNSError
	if errors.As(err, &lookup) {
		text = strings.Replace(text, lookup.Error(), "the network is unavailable (cannot find "+lookup.Name+")", 1)
	}
	for system, words := range map[error]string{
		context.DeadlineExceeded: "it took too long and was stopped",
		context.Canceled:         "it was interrupted",
	} {
		if errors.Is(err, system) {
			text = strings.Replace(text, system.Error(), words, 1)
		}
	}
	return text
}

func pathProblem(e *fs.PathError) string {
	switch {
	case errors.Is(e.Err, fs.ErrNotExist):
		return e.Path + " does not exist"
	case errors.Is(e.Err, fs.ErrPermission):
		return "no permission to " + e.Op + " " + e.Path
	case errors.Is(e.Err, fs.ErrExist):
		return e.Path + " already exists"
	}
	return "cannot " + e.Op + " " + e.Path + " (" + e.Err.Error() + ")"
}

// remedy is the hint for a system error that has an obvious one.
func remedy(err error) string {
	var lookup *net.DNSError
	var timeout net.Error
	switch {
	case errors.As(err, &lookup), errors.As(err, &timeout) && timeout.Timeout() && !errors.Is(err, context.DeadlineExceeded):
		return "check the connection and run the command again"
	}
	return ""
}

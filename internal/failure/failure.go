// Package failure gives every message a user can see one shape (CLAUDE.md
// R14): a first line "ax: <what failed>: <cause>" and, whenever there is a
// remedy, a line "hint: <the exact command, flag or setting>". It also names
// the conditions every command shares, so the same condition reads the same
// wherever it happens, and decides the exit status.
package failure

import (
	"errors"
	"fmt"
	"strings"
)

// Exit statuses.
const (
	StatusOK      = 0
	StatusFailed  = 1
	StatusMisused = 2 // ax was called wrongly: an unknown name, a missing argument
)

// Error is a failure the user can act on.
type Error struct {
	What  string // what failed, such as `unknown command "pln"`
	Why   string // the cause, such as "no command, alias or guide has that name"
	Hint  string // the exact command, flag or setting that helps; "" when there is none
	Usage bool   // ax was called wrongly; the exit status is 2
	Err   error  // the error underneath, for errors.Is and errors.As
}

// Error is the first line without its "ax: " prefix. The hint is not part of
// it, so an error wrapped in more context still reads as one sentence.
func (e *Error) Error() string {
	if e.Why == "" {
		return e.What
	}
	return e.What + ": " + e.Why
}

func (e *Error) Unwrap() error { return e.Err }

// New is a failure with its cause. Use the constructors below for the
// conditions commands share.
func New(what, why string) *Error { return &Error{What: what, Why: why} }

// Newf is New with a formatted cause.
func Newf(what, why string, args ...any) *Error { return New(what, fmt.Sprintf(why, args...)) }

// WithHint sets the remedy and returns e.
func (e *Error) WithHint(format string, args ...any) *Error {
	e.Hint = fmt.Sprintf(format, args...)
	return e
}

// Wrapping records the error underneath and returns e.
func (e *Error) Wrapping(err error) *Error {
	e.Err = err
	return e
}

// Misuse marks e as a mistake in how ax was called and returns e.
func (e *Error) Misuse() *Error {
	e.Usage = true
	return e
}

// During gives an error that carries no shape of its own the shape "<doing>
// failed: <cause>", with system errors put into words. An error that already
// holds an Error is returned as it is.
func During(doing string, err error) error {
	if err == nil {
		return nil
	}
	var shaped *Error
	if errors.As(err, &shaped) || isJoin(err) {
		return err
	}
	return &Error{What: doing + " failed", Why: Explain(err), Hint: remedy(err), Err: err}
}

func isJoin(err error) bool {
	_, ok := err.(interface{ Unwrap() []error })
	return ok
}

// Status is the exit status for err.
func Status(err error) int {
	if err == nil {
		return StatusOK
	}
	status := StatusFailed
	visit(err, func(e error) {
		var shaped *Error
		if errors.As(e, &shaped) && shaped.Usage {
			status = StatusMisused
		}
	})
	return status
}

// Lines renders err as the lines to print on standard error: for each failure
// an "ax: ..." line and, when it has a remedy, a "hint: ..." line.
func Lines(err error) []string {
	var lines []string
	visit(err, func(e error) {
		text := Explain(e)
		var shaped *Error
		hint := remedy(e)
		if errors.As(e, &shaped) {
			text = e.Error() // the Error's own words, with any context around them
			if shaped.Hint != "" {
				hint = shaped.Hint
			}
		}
		lines = append(lines, "ax: "+oneLine(text))
		if hint != "" {
			lines = append(lines, "hint: "+oneLine(hint))
		}
	})
	return lines
}

// visit calls fn for err, or for each error of a joined one.
func visit(err error, fn func(error)) {
	if err == nil {
		return
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, each := range joined.Unwrap() {
			visit(each, fn)
		}
		return
	}
	fn(err)
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

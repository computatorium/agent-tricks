package main

import (
	"fmt"
	"os"
	"time"

	"agenttricks/internal/ui"
)

// reporter shows setup's steps. Results go to stdout; the spinner goes to
// stderr, so a pipe or an agent reading stdout sees only the outcome lines.
type reporter struct {
	out, progress *ui.Printer
	now           func() time.Time
}

func newReporter() *reporter {
	return &reporter{
		out:      ui.New(os.Stdout, ui.Detect(os.Stdout, os.Getenv, ui.ModeAuto)),
		progress: ui.New(os.Stderr, ui.Detect(os.Stderr, os.Getenv, ui.ModeAuto)),
		now:      time.Now,
	}
}

// step runs work under a spinner labelled doing and, when it succeeds and
// done is not empty, reports done with the time taken once that is worth
// reading. A failure is left to the caller, which reports it once.
func (r *reporter) step(doing, done string, work func() error) error {
	start := r.now()
	stop := r.progress.ProgressLive(func() string { return doing + elapsed(r.now().Sub(start)) })
	err := work()
	stop()
	if err == nil && done != "" {
		r.out.Status(ui.StateOK, done+elapsed(r.now().Sub(start)))
	}
	return err
}

// elapsed is the time a step took, shown only past a second so quick steps
// stay short.
func elapsed(d time.Duration) string {
	if d < time.Second {
		return ""
	}
	return fmt.Sprintf(" (%.1fs)", d.Seconds())
}

func (r *reporter) ok(text string)   { r.out.Status(ui.StateOK, text) }
func (r *reporter) warn(text string) { r.out.Status(ui.StateWarn, text) }
func (r *reporter) hint(text string) { r.out.Line("      hint: %s", text) }

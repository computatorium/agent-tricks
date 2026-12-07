package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"agenttricks/internal/process"
)

// Runner runs one command. Tests replace it so no notification is ever shown.
type Runner func(ctx context.Context, argv []string) error

// Notifier delivers notifications. Every operating system fact it uses is a
// field, so one machine can exercise the command construction for all three
// platforms (CLAUDE.md, Tests).
type Notifier struct {
	GOOS     string
	Getenv   func(string) string
	Run      Runner
	Have     func(binary string) bool
	Terminal func() (io.WriteCloser, error) // the controlling terminal, not stdout
}

// System returns a Notifier for the running machine. With detach, desktop
// commands are started and left running so a hook returns at once.
func System(detach bool) Notifier {
	return Notifier{
		GOOS:     runtime.GOOS,
		Getenv:   os.Getenv,
		Run:      commandRunner(detach),
		Have:     func(binary string) bool { _, err := exec.LookPath(binary); return err == nil },
		Terminal: openTerminal,
	}
}

func commandRunner(detach bool) Runner {
	return func(ctx context.Context, argv []string) error {
		if len(argv) == 0 {
			return errors.New("notify: empty command")
		}
		if detach {
			// The child outlives ax on purpose: a hook must return before the
			// desktop service has answered. It is not bound to ctx, which ends
			// when the hook does, nor to the hook's process group or job.
			cmd := exec.Command(argv[0], argv[1:]...)
			if err := process.Detach(cmd); err != nil {
				return err
			}
			return cmd.Process.Release()
		}
		cmd := process.Command(ctx, argv[0], argv[1:]...)
		_, err := process.Output(ctx, cmd)
		return err
	}
}

func openTerminal() (io.WriteCloser, error) {
	return os.OpenFile(terminalPath, os.O_WRONLY, 0)
}

const (
	maxTitle = 200
	maxBody  = 1000 // argv and command lines have hard limits
)

func (m Message) withDefaults() Message {
	m.Title, m.Body = truncate(m.Title, maxTitle), truncate(m.Body, maxBody)
	if m.Title == "" {
		m.Title = "ax"
	}
	if m.Urgency == "" {
		m.Urgency = UrgencyNormal
	}
	return m
}

// Send delivers m on the channels c selects and returns what failed. A
// notification that is switched off is not an error.
func (n Notifier) Send(ctx context.Context, m Message, c Config) error {
	if !c.Allows(m) {
		return nil
	}
	m = m.withDefaults()
	var errs []error
	if c.wantsIn() {
		errs = append(errs, n.sendTerminal(m, c))
	}
	if c.wantsOut() {
		errs = append(errs, n.sendDesktop(ctx, m, c))
	}
	return errors.Join(errs...)
}

func (n Notifier) sendDesktop(ctx context.Context, m Message, c Config) error {
	commands, err := n.desktopCommands(m, c)
	if err != nil {
		return err
	}
	var failures []error
	for _, argv := range commands {
		err := n.Run(ctx, argv)
		if err == nil {
			return nil
		}
		failures = append(failures, fmt.Errorf("run %s: %w", argv[0], err))
	}
	return errors.Join(failures...)
}

// clean removes control characters, which terminals and shells read as
// commands, and trims the result.
func clean(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, text))
}

func truncate(text string, max int) string {
	if r := []rune(text); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return text
}

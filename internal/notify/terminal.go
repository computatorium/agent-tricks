package notify

import (
	"errors"
	"fmt"
	"strings"

	"agenttricks/internal/enum"
)

// Terminal is how a notification travels through the terminal.
type Terminal string

const (
	TerminalAuto   Terminal = "auto"
	TerminalOSC9   Terminal = "osc9"   // iTerm2 style: one message
	TerminalOSC99  Terminal = "osc99"  // kitty notification protocol
	TerminalOSC777 Terminal = "osc777" // rxvt style: title and body
	TerminalBell   Terminal = "bell"
	TerminalOff    Terminal = "off"
)

// Terminals lists every Terminal.
func Terminals() []Terminal {
	return []Terminal{TerminalAuto, TerminalOSC9, TerminalOSC99, TerminalOSC777, TerminalBell, TerminalOff}
}

// ParseTerminal parses a notify.terminal value.
func ParseTerminal(text string) (Terminal, error) {
	return enum.Parse("terminal notification", text, Terminals())
}

// Resolve turns auto into the sequence the running terminal understands. A
// terminal that is not recognised gets the bell, which every terminal accepts.
func (t Terminal) Resolve(getenv func(string) string) Terminal {
	if t != TerminalAuto && t != "" {
		return t
	}
	switch {
	case getenv("KITTY_WINDOW_ID") != "" || getenv("TERM") == "xterm-kitty":
		return TerminalOSC99
	case getenv("ITERM_SESSION_ID") != "" || getenv("TERM_PROGRAM") == "iTerm.app":
		return TerminalOSC9
	case getenv("WEZTERM_PANE") != "" || getenv("TERM_PROGRAM") == "WezTerm",
		getenv("GHOSTTY_RESOURCES_DIR") != "" || getenv("TERM_PROGRAM") == "ghostty",
		getenv("TERM") == "foot":
		return TerminalOSC777
	}
	return TerminalBell
}

// sequence builds the escape sequence for m, wrapped for tmux or screen so it
// reaches the outer terminal.
func (t Terminal) sequence(m Message, getenv func(string) string) string {
	title, body := field(m.Title), field(m.Body)
	var raw string
	switch t {
	case TerminalOSC9:
		raw = "\x1b]9;" + strings.TrimSuffix(title+": "+body, ": ") + "\x07"
	case TerminalOSC99:
		raw = "\x1b]99;i=1:d=0;" + title + "\x1b\\" + "\x1b]99;i=1:p=body;" + body + "\x1b\\"
	case TerminalOSC777:
		raw = "\x1b]777;notify;" + title + ";" + body + "\x07"
	case TerminalBell:
		return "\x07"
	default:
		return ""
	}
	switch {
	case getenv("TMUX") != "":
		return "\x1bPtmux;" + strings.ReplaceAll(raw, "\x1b", "\x1b\x1b") + "\x1b\\"
	case getenv("STY") != "":
		return "\x1bP" + raw + "\x1b\\"
	}
	return raw
}

// field makes text safe inside a sequence: no control characters and no
// semicolon, which separates the fields.
func field(text string) string {
	return strings.ReplaceAll(clean(text), ";", ",")
}

func (n Notifier) sendTerminal(m Message, c Config) error {
	kind := c.Terminal.Resolve(n.Getenv)
	if kind == TerminalOff {
		return nil
	}
	tty, err := n.Terminal()
	if err != nil {
		return fmt.Errorf("open terminal: %w", err)
	}
	_, werr := tty.Write([]byte(kind.sequence(m, n.Getenv)))
	return errors.Join(werr, tty.Close())
}

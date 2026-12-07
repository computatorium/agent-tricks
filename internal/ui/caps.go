package ui

import (
	"io"
	"os"
	"strconv"
	"strings"

	"agenttricks/internal/enum"
)

// Mode is the output.mode setting.
type Mode string

const (
	ModeAuto  Mode = "auto"  // decide from the writer and environment
	ModeRich  Mode = "rich"  // color, Unicode and motion
	ModePlain Mode = "plain" // ASCII, no color, no motion
	ModeJSON  Mode = "json"  // machine-readable
)

// Modes lists every Mode in display order.
func Modes() []Mode { return []Mode{ModeAuto, ModeRich, ModePlain, ModeJSON} }

// ParseMode parses an output.mode value.
func ParseMode(text string) (Mode, error) { return enum.Parse("output mode", text, Modes()) }

// Toggle is an output.color, output.unicode or output.motion value.
type Toggle string

const (
	ToggleAuto Toggle = "auto" // follow the detected capability
	ToggleOn   Toggle = "on"
	ToggleOff  Toggle = "off"
)

// Toggles lists every Toggle in display order.
func Toggles() []Toggle { return []Toggle{ToggleAuto, ToggleOn, ToggleOff} }

// ParseToggle parses an on, off or auto value.
func ParseToggle(kind, text string) (Toggle, error) { return enum.Parse(kind, text, Toggles()) }

// Settings are the output.* settings. The zero value means all auto.
type Settings struct {
	Mode                   Mode
	Color, Unicode, Motion Toggle
	// HarnessCaller says a coding-agent harness runs ax. In auto mode its
	// output is plain even on a pseudo-terminal, because a model reads it.
	HarnessCaller bool
}

// Caps is what the reader on the other end can show.
type Caps struct {
	Terminal bool // the writer is an interactive terminal
	Color    bool
	Depth    Depth // how many colours; DepthNone when Color is off or NO_COLOR is set
	Unicode  bool
	Motion   bool // spinners and in-place redraws are welcome
	JSON     bool // the caller asked for machine-readable output
	Width    int  // columns available; 80 when unknown
}

const defaultWidth = 80

// Detect works out the capabilities of out. getenv is os.Getenv in production
// and a map lookup in tests.
func Detect(out io.Writer, getenv func(string) string, mode Mode) Caps {
	return DetectWith(out, getenv, Settings{Mode: mode})
}

// DetectWith is Detect with the per-capability overrides. An override can turn
// a capability on only where the terminal could show it, so output.color=on
// into a pipe still writes plain text; the forcing modes are rich and plain.
func DetectWith(out io.Writer, getenv func(string) string, s Settings) Caps {
	return detect(terminalOf(out), getenv, s)
}

// detect is DetectWith for an already inspected writer, so tests can describe
// a terminal without a pseudo-terminal.
func detect(info terminalInfo, getenv func(string) string, s Settings) Caps {
	caps := Caps{Width: defaultWidth}
	if columns, err := strconv.Atoi(getenv("COLUMNS")); err == nil && columns > 0 {
		caps.Width = columns
	} else if info.width > 0 {
		caps.Width = info.width
	}
	switch s.Mode {
	case ModeJSON:
		caps.JSON = true
		return caps
	case ModePlain:
		return caps
	case ModeRich:
		caps.Terminal, caps.Color, caps.Unicode, caps.Motion = info.terminal, true, true, true
	default:
		caps.Terminal = info.terminal
		// NO_COLOR asks for plain ASCII (R8), not only for no color.
		if info.terminal && info.ansi && getenv("TERM") != "dumb" && getenv("NO_COLOR") == "" && !s.HarnessCaller {
			caps.Color = true
			caps.Unicode = unicodeTerminal(getenv)
			caps.Motion = true
		}
	}
	caps.Color = apply(s.Color, caps.Color, caps.Terminal && info.ansi)
	caps.Depth = DepthOf(caps.Color, getenv)
	caps.Unicode = apply(s.Unicode, caps.Unicode, caps.Terminal)
	caps.Motion = apply(s.Motion, caps.Motion, caps.Terminal && info.ansi) && caps.Terminal
	return caps
}

// apply combines a toggle with the detected value. "on" needs a terminal that
// can show the capability, so it never forces escape codes into a pipe.
func apply(t Toggle, detected, possible bool) bool {
	switch t {
	case ToggleOn:
		return possible
	case ToggleOff:
		return false
	}
	return detected
}

// terminalInfo describes the file behind a writer.
type terminalInfo struct {
	terminal bool // an interactive terminal
	ansi     bool // it understands escape sequences
	width    int  // columns, 0 when unknown
}

func terminalOf(out io.Writer) terminalInfo {
	file, ok := out.(*os.File)
	if !ok {
		return terminalInfo{}
	}
	return queryTerminal(file)
}

// unicodeTerminal reports whether the locale, or on Windows the terminal
// host, can show UTF-8.
func unicodeTerminal(getenv func(string) string) bool {
	if getenv("WT_SESSION") != "" {
		return true
	}
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if value := getenv(name); value != "" {
			value = strings.ToLower(value)
			return strings.Contains(value, "utf-8") || strings.Contains(value, "utf8")
		}
	}
	return false
}

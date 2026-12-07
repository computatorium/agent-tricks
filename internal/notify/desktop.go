package notify

import (
	"agenttricks/internal/failure"
	"fmt"
	"strings"
)

// Desktop service names, used in status output and errors.
const (
	macScript    = "osascript"
	linuxSend    = "notify-send"
	linuxDBus    = "gdbus"
	windowsShell = "powershell"
	wslShell     = "powershell.exe"
)

// Platform is the desktop route a Notifier would use.
type Platform string

const (
	PlatformMac     Platform = "macos"
	PlatformLinux   Platform = "linux"
	PlatformWindows Platform = "windows"
	PlatformWSL     Platform = "wsl"
)

// Platform returns the desktop route for this machine and the binaries it
// would try, in order.
func (n Notifier) Platform() (Platform, []string) {
	switch n.GOOS {
	case "darwin":
		return PlatformMac, []string{macScript}
	case "windows":
		return PlatformWindows, []string{windowsShell}
	case "linux":
		if n.Getenv("WSL_DISTRO_NAME") != "" || n.Getenv("WSL_INTEROP") != "" {
			return PlatformWSL, []string{wslShell}
		}
		return PlatformLinux, []string{linuxSend, linuxDBus}
	}
	return "", nil
}

// Available reports whether a desktop command exists on this machine.
func (n Notifier) Available() bool {
	_, binaries := n.Platform()
	for _, binary := range binaries {
		if n.Have(binary) {
			return true
		}
	}
	return false
}

// PersistNote says in plain words whether the operating system lets ax keep a
// notification on screen. Where it does not, the user decides.
func PersistNote(p Platform) string {
	switch p {
	case PlatformMac:
		return "macOS lets the user choose Banners or Alerts per app: set Alerts for Script Editor in System Settings > Notifications to keep ax notifications until dismissed"
	case PlatformLinux:
		return "ax asks the notification service to keep them until dismissed; some servers ignore that"
	case PlatformWindows, PlatformWSL:
		return "ax sends reminder toasts with a Dismiss button, which stay until dismissed; Focus assist or Do not disturb can hold them back"
	}
	return "this platform has no desktop notifications"
}

// desktopCommands builds the commands to try, in order.
func (n Notifier) desktopCommands(m Message, c Config) ([][]string, error) {
	platform, binaries := n.Platform()
	persist := c.persistent(m)
	switch platform {
	case PlatformMac:
		return [][]string{macCommand(m, c.Sound)}, nil
	case PlatformWindows, PlatformWSL:
		return [][]string{toastCommand(binaries[0], m, persist, c.Sound)}, nil
	case PlatformLinux:
		var commands [][]string
		if n.Have(linuxSend) {
			commands = append(commands, notifySendCommand(m, persist, c.Sound))
		}
		if n.Have(linuxDBus) {
			commands = append(commands, dbusCommand(m, persist))
		}
		if len(commands) == 0 {
			return nil, failure.MissingTool("send a desktop notification", linuxSend+" (or "+linuxDBus+")", "install libnotify, which provides notify-send")
		}
		return commands, nil
	}
	return nil, failure.Unsupported("send a desktop notification", n.GOOS, "darwin", "linux", "windows").WithHint("ax notify on in")
}

// macCommand passes text as script arguments, never inside script text, so
// quotes in a message cannot change what runs.
func macCommand(m Message, sound bool) []string {
	script := []string{
		"on run argv",
		"display notification (item 2 of argv) with title (item 1 of argv)",
		"end run",
	}
	if sound {
		script[1] += ` sound name "default"`
	}
	argv := []string{macScript}
	for _, line := range script {
		argv = append(argv, "-e", line)
	}
	return append(argv, "--", clean(m.Title), clean(m.Body))
}

func urgencyLevel(u Urgency) int {
	switch u {
	case UrgencyLow:
		return 0
	case UrgencyCritical:
		return 2
	}
	return 1
}

// Expiry in milliseconds: 0 means never expire in the freedesktop
// notification specification.
func expiry(persist bool) int {
	if persist {
		return 0
	}
	return 8000
}

func notifySendCommand(m Message, persist, sound bool) []string {
	argv := []string{
		linuxSend, "--app-name=ax",
		fmt.Sprintf("--urgency=%s", urgencyName(m.Urgency)),
		fmt.Sprintf("--expire-time=%d", expiry(persist)),
	}
	if sound {
		argv = append(argv, "--hint=string:sound-name:message-new-instant")
	} else {
		argv = append(argv, "--hint=boolean:suppress-sound:true")
	}
	return append(argv, "--", clean(m.Title), clean(m.Body))
}

func urgencyName(u Urgency) string {
	switch u {
	case UrgencyLow:
		return "low"
	case UrgencyCritical:
		return "critical"
	}
	return "normal"
}

// dbusCommand calls org.freedesktop.Notifications.Notify directly as a
// fallback when notify-send is missing or fails.
func dbusCommand(m Message, persist bool) []string {
	return []string{
		linuxDBus, "call", "--session",
		"--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications",
		"--method", "org.freedesktop.Notifications.Notify",
		"'ax'", "0", "''", gvariantString(clean(m.Title)), gvariantString(clean(m.Body)), "[]",
		fmt.Sprintf("{'urgency': <byte %d>}", urgencyLevel(m.Urgency)),
		fmt.Sprint(expiry(persist)),
	}
}

// gvariantString quotes text for gdbus, which parses arguments as GVariant text.
func gvariantString(text string) string {
	text = strings.ReplaceAll(text, `\`, `\\`)
	text = strings.ReplaceAll(text, `'`, `\'`)
	return "'" + text + "'"
}

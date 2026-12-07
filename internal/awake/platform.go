package awake

import (
	"fmt"
	"strings"

	"agenttricks/internal/enum"
)

// Platform is an operating system ax can hold awake on. Planning takes it as
// a value so one machine can test the commands of all three.
type Platform string

const (
	PlatformDarwin  Platform = "darwin"
	PlatformLinux   Platform = "linux"
	PlatformWindows Platform = "windows"
)

// Platforms lists every Platform.
func Platforms() []Platform { return []Platform{PlatformDarwin, PlatformLinux, PlatformWindows} }

// ParsePlatform parses a GOOS value.
func ParsePlatform(text string) (Platform, error) {
	return enum.Parse("platform", text, Platforms())
}

// Windows execution-state flags for SetThreadExecutionState.
const (
	esContinuous      uint32 = 0x80000000
	esSystemRequired  uint32 = 0x00000001
	esDisplayRequired uint32 = 0x00000002
)

// Plan is what holding a set of targets means on one platform.
type Plan struct {
	Inhibitors  [][]string // long-lived commands the holder keeps running
	ExecState   uint32     // Windows: flags the holder sets on its own thread
	ChangeLid   bool       // Windows: snapshot the current scheme before changing its lid action
	Unsupported []Target
	Notes       []string
	Supported   []Target
}

// PlanOptions carries what planning needs to know about the machine.
type PlanOptions struct {
	HolderPID int
	Reason    string
	Elevate   bool
	Has       func(name string) bool // whether an executable is on PATH
}

// watchHolder is a POSIX loop that ends when the holder does, so an inhibitor
// never outlives a crashed holder by more than a couple of seconds.
const watchHolder = `while kill -0 "$1" 2>/dev/null; do sleep 2; done`

// BuildPlan maps targets to platform mechanisms.
func BuildPlan(p Platform, targets []Target, o PlanOptions) Plan {
	switch p {
	case PlatformDarwin:
		return planDarwin(targets, o)
	case PlatformLinux:
		return planLinux(targets, o)
	case PlatformWindows:
		return planWindows(targets, o)
	}
	var pl Plan
	for _, t := range targets {
		pl.unsupported(t, "this operating system has no supported way to stay awake")
	}
	return pl
}

func (pl *Plan) unsupported(t Target, why string) {
	pl.Unsupported = append(pl.Unsupported, t)
	pl.Notes = append(pl.Notes, fmt.Sprintf("%s: %s", t, why))
}

func planDarwin(targets []Target, o PlanOptions) Plan {
	var pl Plan
	flags := map[Target]string{TargetIdle: "-i", TargetDisplay: "-d", TargetDisk: "-m", TargetSleep: "-s"}
	argv := []string{"caffeinate"}
	for _, t := range targets {
		flag, ok := flags[t]
		if !ok {
			pl.unsupported(t, "macOS cannot automatically restore lid-close sleep after the holder exits")
			continue
		}
		argv = append(argv, flag)
		pl.Supported = append(pl.Supported, t)
	}
	if len(argv) > 1 {
		pl.Inhibitors = [][]string{append(argv, "-w", fmt.Sprint(o.HolderPID))}
	}
	return pl
}

func planLinux(targets []Target, o PlanOptions) Plan {
	var pl Plan
	systemd := o.Has != nil && o.Has("systemd-inhibit")
	gnome := o.Has != nil && o.Has("gnome-session-inhibit")
	var logind, session []string
	for _, t := range targets {
		switch {
		case t == TargetDisk:
			pl.unsupported(t, "Linux has no inhibitor for disk spin-down")
		case systemd && t == TargetLid:
			logind = append(logind, "handle-lid-switch")
		case systemd:
			logind = append(logind, map[Target]string{TargetIdle: "idle", TargetDisplay: "idle", TargetSleep: "sleep"}[t])
		case gnome && t == TargetLid:
			pl.unsupported(t, "lid-close needs systemd-inhibit, which is not installed")
		case gnome:
			session = append(session, map[Target]string{TargetIdle: "idle", TargetDisplay: "idle", TargetSleep: "suspend"}[t])
		default:
			pl.unsupported(t, "neither systemd-inhibit nor gnome-session-inhibit is installed")
		}
		if !contains(pl.Unsupported, t) {
			pl.Supported = append(pl.Supported, t)
		}
	}
	watch := []string{"sh", "-c", watchHolder, "ax-awake", fmt.Sprint(o.HolderPID)}
	if what := unique(logind); len(what) > 0 {
		pl.Inhibitors = append(pl.Inhibitors, append([]string{"systemd-inhibit", "--what=" + strings.Join(what, ":"), "--who=ax", "--why=" + o.Reason, "--mode=block"}, watch...))
	}
	if what := unique(session); len(what) > 0 {
		pl.Inhibitors = append(pl.Inhibitors, append([]string{"gnome-session-inhibit", "--inhibit", strings.Join(what, ":"), "--reason", o.Reason}, watch...))
	} else if gnome && systemd && (contains(targets, TargetDisplay) || contains(targets, TargetIdle)) {
		// GNOME suspends and blanks on idle through its own session manager,
		// which listens to its inhibitors, not to logind's idle lock, so idle
		// and display ask it as well whenever it is installed.
		pl.Inhibitors = append(pl.Inhibitors, append([]string{"gnome-session-inhibit", "--inhibit", "idle", "--reason", o.Reason}, watch...))
	}
	return pl
}

func planWindows(targets []Target, o PlanOptions) Plan {
	var pl Plan
	for _, t := range targets {
		switch t {
		case TargetSleep:
			// ES_SYSTEM_REQUIRED only holds off idle sleep; it cannot stop a
			// sleep the user or an app asks for, so it must not be reported as
			// holding this target.
			pl.unsupported(t, "Windows cannot block a sleep you ask for; the idle target holds off idle sleep")
			continue
		case TargetIdle:
			pl.ExecState |= esSystemRequired
		case TargetDisplay:
			pl.ExecState |= esDisplayRequired
		case TargetLid:
			if !o.Elevate {
				pl.unsupported(t, "changes the active power plan; run ax awake on with --elevate to allow it, ax awake off restores it")
				continue
			}
			pl.ChangeLid = true
		default:
			pl.unsupported(t, "Windows has no way to hold off disk spin-down")
			continue
		}
		pl.Supported = append(pl.Supported, t)
	}
	if pl.ExecState != 0 {
		pl.ExecState |= esContinuous
	}
	return pl
}

// lidCommands sets the lid-close action for AC and battery of the active
// power plan (0 is "do nothing").
func lidCommands(scheme, ac, dc string) [][]string {
	base := []string{"powercfg", "/setacvalueindex", scheme, "SUB_BUTTONS", "LIDACTION", ac}
	battery := []string{"powercfg", "/setdcvalueindex", scheme, "SUB_BUTTONS", "LIDACTION", dc}
	return [][]string{base, battery}
}

func contains[T comparable](list []T, want T) bool {
	for _, have := range list {
		if have == want {
			return true
		}
	}
	return false
}

func unique(list []string) []string {
	var out []string
	for _, item := range list {
		if item != "" && !contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

// sudoCommand starts every step that needs elevated rights.
const sudoCommand = "sudo"

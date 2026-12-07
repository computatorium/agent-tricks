// Package awake stops the computer sleeping while agents work (CLAUDE.md R3).
// Owners share a hold according to their power policies. The last release
// starts the configured linger period before the hold ends.
package awake

import (
	"context"
	"time"

	"agenttricks/internal/enum"
)

// Target is one kind of sleep to hold off.
type Target string

const (
	TargetIdle    Target = "idle"    // system sleep after inactivity
	TargetDisplay Target = "display" // display sleep, screen saver and idle lock
	TargetDisk    Target = "disk"    // disk idle spin-down
	TargetSleep   Target = "sleep"   // sleep the system was asked to enter
	TargetLid     Target = "lid"     // sleep on closing the lid
)

// Targets lists every Target.
func Targets() []Target {
	return []Target{TargetIdle, TargetDisplay, TargetDisk, TargetSleep, TargetLid}
}

// ParseTargets parses an awake.inhibit value.
func ParseTargets(text string) ([]Target, error) {
	return enum.ParseList("sleep target", text, Targets())
}

// Power is the power condition under which the hold applies.
type Power string

const (
	PowerAny Power = "any" // on battery too
	PowerAC  Power = "ac"  // only while plugged in
)

// Powers lists every Power.
func Powers() []Power { return []Power{PowerAny, PowerAC} }

// ParsePower parses an awake.power value.
func ParsePower(text string) (Power, error) { return enum.Parse("power condition", text, Powers()) }

// Config is the awake.* settings in typed form.
type Config struct {
	Targets      []Target
	Power        Power
	BatteryFloor int           // release below this battery percentage; 0 disables
	Timeout      time.Duration // release after this long; 0 means no limit
	Linger       time.Duration // stay held this long after the last owner releases
	// Elevate allows steps that change persistent system settings or need
	// sudo, such as lid-close sleep. Without it those targets are reported
	// in State.Unsupported with the reason. Set it only for the foreground
	// ax awake on command: the steps run there, with the terminal attached,
	// and never from a hook or the detached holder.
	Elevate bool
}

// Owner is one reason the machine is being kept awake.
type Owner struct {
	Name  string    `json:"name"`          // for example "manual", "session:claude:abc123", "run:20261118-1"
	PID   int       `json:"pid,omitempty"` // when set, the owner ends with this process
	Since time.Time `json:"since"`
	Until time.Time `json:"until,omitzero"`
}

// State is what is held right now and why.
type State struct {
	Held        bool      `json:"held"`
	Targets     []Target  `json:"targets,omitempty"`
	Unsupported []Target  `json:"unsupported,omitempty"` // wanted but not available on this platform or without elevation
	Notes       []string  `json:"notes,omitempty"`       // why each unsupported target is, and what the user can do
	Owners      []Owner   `json:"owners,omitempty"`
	OnBattery   bool      `json:"on_battery"`
	Paused      string    `json:"paused,omitempty"` // why the hold is suspended, such as "on battery"
	Until       time.Time `json:"until,omitzero"`   // when the timeout will release the hold
	Pending     []string  `json:"pending,omitempty"`
}

// SessionTTL is how long a hook-created session owner lasts without being
// refreshed. Hooks have no process to tie it to, so an expiry bounds what a
// session that never reported its end can hold.
const SessionTTL = 12 * time.Hour

// WorkingTTL bounds the owner a prompt creates: an agent whose stop event
// never arrives must not hold the machine as long as a whole session.
const WorkingTTL = 2 * time.Hour

// SessionOwner is the owner a hook registers for a harness session. Each
// session start acquires it again, which moves Until on.
func SessionOwner(name string, now time.Time) Owner {
	return Owner{Name: name, Since: now, Until: now.Add(SessionTTL)}
}

// WorkingOwner is the owner a hook registers while an agent works on a prompt.
func WorkingOwner(name string, now time.Time) Owner {
	return Owner{Name: name, Since: now, Until: now.Add(WorkingTTL)}
}

// RunOwnerName is the owner name of an ax run, "run:" plus its ID.
func RunOwnerName(runID string) string { return "run:" + runID }

// RunOwner is the owner for "while an ax run is active". The run path calls
// Acquire with it when the run starts and Release with RunOwnerName when it
// ends; pid is the process running it, so a crash releases the hold too.
func RunOwner(runID string, pid int, now time.Time) Owner {
	return Owner{Name: RunOwnerName(runID), PID: pid, Since: now}
}

// Acquire registers owner as wanting the machine awake and starts the
// inhibitor if it is not already held.
func Acquire(ctx context.Context, owner Owner, c Config) error {
	return NewManager().Acquire(ctx, owner, c)
}

// Release removes owner. When no owner remains the inhibitor is released
// after Config.Linger.
func Release(ctx context.Context, name string) error {
	return NewManager().Release(ctx, name)
}

// Off drops every owner, stops the inhibitor and undoes any elevated step.
// Uninstall calls it too.
func Off(ctx context.Context) error { return NewManager().Off(ctx) }

// Status reports the current hold.
func Status(ctx context.Context) (State, error) { return NewManager().Status(ctx) }

// Hold runs the holder loop until ctx ends. It is what the detached process
// started by Acquire runs (ax awake hold).
func Hold(ctx context.Context) error { return NewManager().Hold(ctx) }

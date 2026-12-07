// Package notify tells the user that something needs them or has finished
// (CLAUDE.md R10): on the desktop through the operating system's notification
// service, and inside the harness through the terminal.
package notify

import (
	"context"
	"slices"
	"time"

	"agenttricks/internal/enum"
)

// Channel is where a notification is delivered.
type Channel string

const (
	ChannelOff  Channel = "off"
	ChannelIn   Channel = "in"   // inside the harness: terminal escape or harness-native
	ChannelOut  Channel = "out"  // the desktop notification service
	ChannelBoth Channel = "both" // in and out
)

// Channels lists every Channel.
func Channels() []Channel { return []Channel{ChannelOff, ChannelIn, ChannelOut, ChannelBoth} }

// ParseChannel parses a notify.channel value.
func ParseChannel(text string) (Channel, error) {
	return enum.Parse("notification channel", text, Channels())
}

// Event is what happened. Each has its own switch in notify.events.
type Event string

const (
	EventAgentFinished   Event = "agent-finished"
	EventInputNeeded     Event = "input-needed"
	EventRunFinished     Event = "run-finished"
	EventReviewFinished  Event = "review-finished"
	EventCheckFailed     Event = "check-failed"
	EventCommandFinished Event = "command-finished"
	EventError           Event = "error"
	EventSuggestion      Event = "suggestion"
	EventDataStale       Event = "data-stale"
	EventAwakeChanged    Event = "awake-changed"
	EventBudget          Event = "budget"
)

// Events lists every Event.
func Events() []Event {
	return []Event{EventAgentFinished, EventInputNeeded, EventRunFinished, EventReviewFinished, EventCheckFailed,
		EventCommandFinished, EventError, EventSuggestion, EventDataStale, EventAwakeChanged, EventBudget}
}

// ParseEvent parses an event name.
func ParseEvent(text string) (Event, error) { return enum.Parse("notification event", text, Events()) }

// Urgency is how hard a notification should try to be seen.
type Urgency string

const (
	UrgencyLow      Urgency = "low"
	UrgencyNormal   Urgency = "normal"
	UrgencyCritical Urgency = "critical"
)

// Urgencies lists every Urgency.
func Urgencies() []Urgency { return []Urgency{UrgencyLow, UrgencyNormal, UrgencyCritical} }

// Message is one notification.
type Message struct {
	Event   Event
	Title   string
	Body    string
	Urgency Urgency
	Group   string        // notifications sharing a group replace each other where the OS supports it
	Took    time.Duration // how long the finished work ran; zero when not applicable
}

// Persist says which desktop notifications stay on screen until dismissed.
type Persist string

const (
	PersistAlways Persist = "always"
	PersistUrgent Persist = "urgent" // only critical notifications
	PersistNever  Persist = "never"
)

// Persists lists every Persist.
func Persists() []Persist { return []Persist{PersistAlways, PersistUrgent, PersistNever} }

// ParsePersist parses a notify.persist value.
func ParsePersist(text string) (Persist, error) {
	return enum.Parse("persist mode", text, Persists())
}

// Config is the notify.* settings in typed form. The command layer builds it
// from settings so this package does not depend on them.
type Config struct {
	Channel  Channel
	Events   []Event
	Persist  Persist
	Sound    bool
	Terminal Terminal
	After    time.Duration
}

// Allows reports whether m should be delivered at all. Work shorter than
// Config.After is skipped when the caller knows how long it ran (Took > 0).
func (c Config) Allows(m Message) bool {
	if c.Channel == ChannelOff || !slices.Contains(c.Events, m.Event) {
		return false
	}
	return m.Took <= 0 || m.Took >= c.After
}

func (c Config) wantsIn() bool  { return c.Channel == ChannelIn || c.Channel == ChannelBoth }
func (c Config) wantsOut() bool { return c.Channel == ChannelOut || c.Channel == ChannelBoth }

// persistent reports whether a desktop notification for m should stay up.
func (c Config) persistent(m Message) bool {
	return c.Persist == PersistAlways || (c.Persist == PersistUrgent && m.Urgency == UrgencyCritical)
}

// Send delivers m on the configured channels using the real system. It
// returns nil without doing anything when Allows is false.
func Send(ctx context.Context, m Message, c Config) error {
	return System(false).Send(ctx, m, c)
}

// Package hook handles events that harnesses report to ax (CLAUDE.md R5).
// Every harness names its hook points differently; Event is the shared
// vocabulary that adapters map their native names onto.
package hook

import "agenttricks/internal/enum"

// Event is a harness-neutral hook point.
type Event string

const (
	EventSessionStart Event = "session-start"
	EventSessionEnd   Event = "session-end"
	EventPrompt       Event = "prompt"        // the user submitted a prompt; the agent starts working
	EventStop         Event = "stop"          // the agent finished its turn
	EventInputNeeded  Event = "input-needed"  // the agent is waiting for permission or an answer
	EventTool         Event = "tool"          // a tool call started or finished
	EventSubagentStop Event = "subagent-stop" // a delegated agent finished
	EventCompact      Event = "compact"       // the conversation is about to be compacted
)

// Events lists every Event.
func Events() []Event {
	return []Event{EventSessionStart, EventSessionEnd, EventPrompt, EventStop, EventInputNeeded, EventTool, EventSubagentStop, EventCompact}
}

// ParseEvent parses an event name.
func ParseEvent(text string) (Event, error) { return enum.Parse("hook event", text, Events()) }

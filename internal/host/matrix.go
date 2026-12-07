package host

import (
	"strings"

	"agenttricks/internal/hook"
)

// Capability is what ax can do in one harness. ax help hosts renders these
// rows, so the guide is the adapter table and cannot drift from it (R1, R12).
type Capability struct {
	Harness  string `json:"harness"`
	Name     string `json:"name"`
	Skill    string `json:"skill"`    // how the user reaches ax in chat
	Sessions string `json:"sessions"` // the workers ax run can start, or why none
	Hooks    string `json:"hooks"`    // the events ax can hook, or "none"
	// AwakeByHook and NotifyByHook say whether the hooks are enough to keep the
	// computer awake and to report a finished agent.
	AwakeByHook  bool `json:"awake_by_hook"`
	NotifyByHook bool `json:"notify_by_hook"`
	// HookNote is the source of the hook format or, where hooks are off, why.
	HookNote string `json:"hook_note"`
}

// Capabilities lists every harness in adapter order.
func Capabilities() []Capability {
	rows := make([]Capability, len(adapters))
	for i, a := range adapters {
		events, note := HookSupport(a.Name)
		rows[i] = Capability{
			Harness: a.DisplayName, Name: a.Name, Skill: a.SkillCommand, Sessions: sessionCell(a.Info), Hooks: hooksCell(events),
			AwakeByHook:  hasAll(events, hook.EventSessionStart, hook.EventSessionEnd) || hasAll(events, hook.EventPrompt, hook.EventStop),
			NotifyByHook: hasAll(events, hook.EventStop),
			HookNote:     note,
		}
	}
	return rows
}

func sessionCell(info Info) string {
	if info.RunNote != "" {
		return "none: " + info.RunNote
	}
	var modes []string
	if info.ReadOnly {
		modes = append(modes, "read-only")
	}
	if info.WorkspaceWrite {
		modes = append(modes, "workspace write")
	}
	var selects []string
	if info.Model {
		selects = append(selects, "model")
	}
	if info.Effort {
		selects = append(selects, "effort")
	}
	text := strings.Join(modes, ", ")
	if len(selects) != 0 {
		text += "; select " + strings.Join(selects, " and ")
	}
	return text
}

func hooksCell(events []hook.Event) string {
	if len(events) == 0 {
		return "none"
	}
	names := make([]string, len(events))
	for i, event := range events {
		names[i] = string(event)
	}
	return strings.Join(names, ", ")
}

func hasAll(events []hook.Event, wanted ...hook.Event) bool {
	for _, event := range wanted {
		found := false
		for _, have := range events {
			found = found || have == event
		}
		if !found {
			return false
		}
	}
	return true
}

package settings

import "agenttricks/internal/catalog"

// Settings for output, keep-awake, notifications, hooks, model advice and
// reset. Everything that acts on the machine defaults to off (CLAUDE.md R11).

var planFormats = []string{"compact", "table", "text", "prompt", "markdown", "json"}

var efforts = catalog.EffortNames()

var onOffAuto = []string{"auto", "on", "off"}

var outputKeys = []Spec{
	{"output.mode", "Output", KindEnum, []string{"auto", "rich", "plain", "json"}, "auto", "Detect the reader, or force rich terminal, plain or JSON output."},
	{"output.plan", "Output", KindEnum, planFormats, "compact", "Default view of a plan."},
	{"output.expand", "Output", KindEnum, planFormats, "prompt", "Default export format of ax expand."},
	{"output.color", "Output", KindEnum, onOffAuto, "auto", "Use color."},
	{"output.unicode", "Output", KindEnum, onOffAuto, "auto", "Use Unicode symbols and box drawing."},
	{"output.motion", "Output", KindEnum, onOffAuto, "auto", "Show spinners and redraw in place."},
}

var awakeKeys = []Spec{
	{"awake.auto", "Keep-awake", KindEnum, []string{"off", "working", "session"}, "off", "Keep the computer awake by itself: never, while an agent is working, or while a harness session is open."},
	{"awake.inhibit", "Keep-awake", KindList, []string{"idle", "display", "disk", "sleep", "lid"}, "idle", "What to hold off: idle sleep, display sleep, disk sleep, requested system sleep, lid-close sleep."},
	{"awake.power", "Keep-awake", KindEnum, []string{"any", "ac"}, "any", "Hold on any power source, or only while plugged in."},
	{"awake.battery_floor", "Keep-awake", KindInt, []string{"0", "100"}, "0", "Release when the battery falls below this percentage. 0 means no floor."},
	{"awake.timeout", "Keep-awake", KindDuration, nil, "12h", "Release after this long even if still wanted. 0s means no limit."},
	{"awake.linger", "Keep-awake", KindDuration, nil, "0s", "Stay awake this long after the last agent stops."},
}

var notifyKeys = []Spec{
	{"notify.channel", "Notifications", KindEnum, []string{"off", "in", "out", "both"}, "off", "Where notifications go: nowhere, inside the harness, the desktop, or both."},
	{"notify.events", "Notifications", KindList, []string{"agent-finished", "input-needed", "run-finished", "review-finished", "check-failed", "command-finished", "error", "suggestion", "data-stale", "awake-changed", "budget"}, "agent-finished,input-needed,run-finished,review-finished,check-failed,command-finished,error,budget", "Which events notify."},
	{"notify.persist", "Notifications", KindEnum, []string{"always", "urgent", "never"}, "always", "Keep desktop notifications on screen until dismissed: always, only urgent ones, or never."},
	{"notify.sound", "Notifications", KindEnum, []string{"off", "on"}, "off", "Play the system notification sound."},
	{"notify.terminal", "Notifications", KindEnum, []string{"auto", "osc9", "osc99", "osc777", "bell", "off"}, "auto", "How to notify through the terminal."},
	{"notify.after", "Notifications", KindDuration, nil, "10s", "Skip finished notifications for work shorter than this."},
}

var hookKeys = []Spec{
	{"hook.events", "Hooks", KindList, []string{"session-start", "session-end", "prompt", "stop", "input-needed", "tool", "subagent-stop", "compact"}, "session-start,session-end,prompt,stop,input-needed", "Which harness events ax handles."},
	{"hook.context", "Hooks", KindEnum, []string{"off", "brief"}, "off", "Whether a hook may add text to the model's context."},
}

var modelKeys = []Spec{
	{"provider", "Models", KindText, []string{"provider or configured route"}, "", "Resolve unqualified model names on this route. Empty follows the harness."},
	{"model", "Models", KindText, []string{"alias", "family@latest", "route/exact-id"}, "", "Model for all roles in this layer."},
	{"effort", "Models", KindEnum, efforts, "", "Reasoning effort for all roles in this layer. Empty uses each role's default."},
	{"role.ROLE.model", "Models", KindText, []string{"alias", "family@latest", "route/exact-id"}, "", "Model for one role."},
	{"role.ROLE.effort", "Models", KindEnum, efforts, "", "Effort for one role. Support depends on the model."},
	{"preview", "Models", KindBool, nil, "false", "Allow models the catalog marks as preview."},
	{"alias.NAME", "Models", KindText, []string{"model selector"}, "", "Give a model a short name."},
	{"route.NAME", "Models", KindText, []string{"route binding"}, "", "Allow a provider or local deployment in the plan."},
	{"inventory.endpoint", "Models", KindText, []string{"HTTP(S) URL"}, "", "Model inventory endpoint."},
	{"inventory.account", "Models", KindText, []string{"account label"}, "", "Keep each account's inventory in a separate cache."},
	{"inventory.route", "Models", KindText, []string{"route name"}, "", "Label models from this endpoint. The default is the provider."},
	{"inventory.api", "Models", KindEnum, []string{"openai", "ollama"}, "", "Inventory protocol."},
	{"on_model_change.history", "Models", KindEnum, []string{"keep", "archive-and-start-fresh"}, "keep", "What happens to managed context when a model changes."},
	{"on_model_change.model_overrides", "Models", KindEnum, []string{"revalidate"}, "revalidate", "Explicit model and effort choices are checked at each new run."},
	{"suggest.show", "Models", KindEnum, []string{"off", "plan", "all"}, "plan", "Suggest a better model or reasoning effort: never, in plan output, or also through hooks and notifications."},
	{"models.stale_after", "Models", KindDuration, nil, "720h", "Warn when model data is older than this."},
}

var resetKeys = []Spec{
	{"reset.backups", "Reset", KindInt, nil, "3", "How many reset backups to keep."},
}

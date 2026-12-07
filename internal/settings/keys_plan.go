package settings

import "agenttricks/internal/host"

// hostNames are the harness names the host table knows, so the hint never
// lists a different set than the adapters.
func hostNames() []string {
	infos := host.List()
	names := make([]string, len(infos))
	for i, info := range infos {
		names[i] = info.Name
	}
	return names
}

// planKeys are the settings for plans, harness selection, features and command
// names. It is a function because the harness hint comes from the host table.
func planKeys() []Spec {
	return []Spec{
		{"harness", "Plans", KindText, hostNames(), "codex", "Harness whose defaults apply."},
		{"counts", "Plans", KindEnum, []string{"each", "total"}, "each", "Count children per owner or across all owners."},
		{"agents", "Plans", KindInt, []string{"0"}, "", "Total delegates outside the current session. Unset takes the count from the shape."},
		{"max_parallel", "Plans", KindInt, []string{"1"}, "4", "Limit live sessions, including the root."},
		{"repairs", "Plans", KindInt, []string{"0"}, "1", "Limit repair rounds after accepted findings."},
		{"phases", "Plans", KindList, []string{"review", "fix", "integrate"}, "", "Additional phases in the workflow."},
		{"feature.NAME", "Plans", KindBool, nil, "true", "Enable or disable a feature or group. ax features lists the names."},
		{"abbreviation.NAME", "Plans", KindText, []string{"command words or JSON argv"}, "", "Give a command a short name. ax alias keeps exact arguments."},
	}
}

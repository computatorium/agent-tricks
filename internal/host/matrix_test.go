package host

import (
	"strings"
	"testing"
)

// The capability rows that ax help hosts renders come from the adapter table:
// one row per adapter, each saying how to reach ax, what ax run can start or
// why not, and where the hook facts come from.
func TestCapabilitiesCoverEveryAdapter(t *testing.T) {
	rows := Capabilities()
	if len(rows) != len(adapters) {
		t.Fatalf("%d rows for %d adapters", len(rows), len(adapters))
	}
	for i, row := range rows {
		if row.Name != adapters[i].Name || row.Harness == "" || row.Skill == "" || row.Sessions == "" || row.Hooks == "" || row.HookNote == "" {
			t.Errorf("incomplete row %+v", row)
		}
		if (row.AwakeByHook || row.NotifyByHook) && row.Hooks == "none" {
			t.Errorf("%s claims hook features without hooks", row.Name)
		}
		if adapters[i].RunNote != "" && !strings.HasPrefix(row.Sessions, "none: ") {
			t.Errorf("%s cannot start sessions and its row does not say so: %q", row.Name, row.Sessions)
		}
	}
}

func TestEveryAdapterHasADisplayNameAndAWayToRunOrASaidReason(t *testing.T) {
	for _, a := range adapters {
		if a.DisplayName == "" || a.SkillCommand == "" || a.skillDir == nil {
			t.Errorf("%s lacks a display name, skill command or skill directory", a.Name)
		}
		if a.RunNote == "" && a.build == nil {
			t.Errorf("%s can neither start sessions nor says why not", a.Name)
		}
		events, note := HookSupport(a.Name)
		if len(events) == 0 && note == "" {
			t.Errorf("%s has no hooks and no reason", a.Name)
		}
	}
}

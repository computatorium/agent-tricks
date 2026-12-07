package login

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/settings"
)

// The account.share setting lists the shared parts of the harness table, so
// a part added to the table cannot be left out of the setting.
func TestAccountShareSettingListsEveryPartOfTheTable(t *testing.T) {
	var want []string
	for _, a := range Adapters() {
		for _, share := range a.Share {
			if name := strings.ToLower(share.Path); share.Mode != ShareAlways && !slices.Contains(want, name) {
				want = append(want, name)
			}
		}
	}
	spec, ok := settings.Lookup("account.share")
	if !ok {
		t.Fatal("account.share is not registered")
	}
	slices.Sort(want)
	got := slices.Sorted(slices.Values(spec.Values))
	if !slices.Equal(got, want) {
		t.Errorf("account.share accepts %q, the table shares %q", got, want)
	}
	if spec.Kind != settings.KindList || spec.Category != "Accounts" || spec.Default != "" {
		t.Errorf("spec = %+v", spec)
	}
}

// A list setting is stored in lower case, so Add must match CLAUDE.md as claude.md.
func TestAddLinksPartsNamedInAnyCase(t *testing.T) {
	b := newBed(t, "linux")
	b.write(".claude/CLAUDE.md", "memory")
	b.write(".claude/settings.json", "{}")
	added, err := b.m.Add(context.Background(), AddRequest{Harness: "claude", Name: "work", Share: []string{"claude.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Links) != 1 || !strings.HasSuffix(added.Links[0].Path, "CLAUDE.md") {
		t.Fatalf("links = %+v, want only CLAUDE.md", added.Links)
	}
	if _, err := os.Lstat(b.path(".claude-work/settings.json")); err == nil {
		t.Error("settings.json was linked though only claude.md was asked for")
	}
}

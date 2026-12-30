package login

import "testing"

func TestNicknamesNameTheDefaultOnlyOnceThereIsAnotherAccount(t *testing.T) {
	b := newBed(t, "linux")
	registered, err := b.m.UsageAccounts()
	if err != nil || len(registered) != 0 {
		t.Fatalf("Nicknames before any account = %v, %v; want none", registered, err)
	}
	added := b.add("claude", "Work")
	registered, err = b.m.UsageAccounts()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, entry := range registered {
		names[entry.Dir] = entry.Nickname
		if entry.ID == "" || entry.Harness != "claude" {
			t.Fatalf("missing login identity: %+v", entry)
		}
	}
	want := map[string]string{added.Account.Dir: "Work", b.path(".claude"): "default"}
	if len(names) != len(want) {
		t.Fatalf("Nicknames = %v, want %v", names, want)
	}
	for dir, nickname := range want {
		if names[dir] != nickname {
			t.Errorf("Nicknames[%s] = %q, want %q", dir, names[dir], nickname)
		}
	}
}

package login

import "testing"

func TestNicknamesNameTheDefaultOnlyOnceThereIsAnotherAccount(t *testing.T) {
	b := newBed(t, "linux")
	names, err := b.m.Nicknames()
	if err != nil || len(names) != 0 {
		t.Fatalf("Nicknames before any account = %v, %v; want none", names, err)
	}
	added := b.add("claude", "Work")
	names, err = b.m.Nicknames()
	if err != nil {
		t.Fatal(err)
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

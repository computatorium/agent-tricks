package usage

import "testing"

func TestAccountDisplay(t *testing.T) {
	tests := []struct {
		name            string
		nickname, label string
		want            string
	}{
		{"both", "work", "a@x.com", "work (a@x.com)"},
		{"label only", "", "a@x.com", "a@x.com"},
		{"nickname only", "work", "", "work"},
		{"same", "codex", "codex", "codex"},
		{"neither", "", "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := (Account{Nickname: test.nickname, Label: test.label}).Display(); got != test.want {
				t.Errorf("Display() = %q, want %q", got, test.want)
			}
		})
	}
}

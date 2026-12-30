package account

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkedDirectoryIsTheSameAccountAndCarriesItsNickname(t *testing.T) {
	h := newHarness(t)
	h.write(".claude.json", `{"oauthAccount":{"emailAddress":"me@example.test","organizationType":"claude_max"}}`)
	h.write("work/.claude.json", `{"oauthAccount":{"emailAddress":"w@example.test","organizationType":"claude_pro"}}`)
	h.write(".claude/settings.json", `{}`)
	if err := os.Symlink(filepath.Join(h.home, ".claude"), filepath.Join(h.home, "alias")); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	work := filepath.Join(h.home, "work")
	h.opts.ExtraDirs = map[string][]string{"claude": {filepath.Join(h.home, "alias"), work}}
	h.opts.Logins = map[Directory]Login{{"claude", work}: {ID: "unchanging", Nickname: "work"}}
	accounts := h.tracker().Accounts()
	if len(accounts) != 2 {
		t.Fatalf("accounts = %v, want the default and work once each", keys(accounts))
	}
	for _, account := range accounts {
		want := ""
		if account.Label == "w@example.test" {
			want = "work"
			if account.LoginID != "unchanging" {
				t.Errorf("missing registry id: %+v", account)
			}
		}
		if account.Nickname != want {
			t.Errorf("account %q has nickname %q, want %q", account.Label, account.Nickname, want)
		}
	}
}

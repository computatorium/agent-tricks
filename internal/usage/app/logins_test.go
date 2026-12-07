package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLogins is an account registry with fixed answers.
type fakeLogins struct {
	dirs  map[string][]string
	names map[string]string
}

func (f fakeLogins) UsageDirs() (map[string][]string, error) { return f.dirs, nil }
func (f fakeLogins) Nicknames() (map[string]string, error)   { return f.names, nil }

func TestAccountDirectoriesAreReadWithoutUsageDirs(t *testing.T) {
	f := newFixture(t)
	work := filepath.Join(f.home, "accounts", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"a@x.com","organizationType":"claude_max"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	req := f.request(map[string]string{"offline": "true"}, "accounts")
	req.Base.Logins = fakeLogins{dirs: map[string][]string{"claude": {work}}, names: map[string]string{work: "work"}}
	if err := Run(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "work (a@x.com)") {
		t.Errorf("ax usage accounts does not show the label form:\n%s", f.out.String())
	}

	f.out.Reset()
	f.json = true
	req = f.request(map[string]string{"offline": "true"}, "accounts")
	req.Base.Logins = fakeLogins{dirs: map[string][]string{"claude": {work}}, names: map[string]string{work: "work"}}
	if err := Run(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Accounts []struct{ Label, Nickname string }
	}
	if err := json.Unmarshal(f.out.Bytes(), &doc); err != nil {
		t.Fatalf("json: %v\n%s", err, f.out.String())
	}
	if len(doc.Accounts) != 1 || doc.Accounts[0].Label != "a@x.com" || doc.Accounts[0].Nickname != "work" {
		t.Errorf("accounts = %+v, want one with label a@x.com and nickname work", doc.Accounts)
	}
}

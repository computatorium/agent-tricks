package login

import (
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"agenttricks/internal/host"
	"agenttricks/internal/reset"
	"agenttricks/internal/secret"
)

func TestTableRowsAreComplete(t *testing.T) {
	if got := strings.Join(Names(), " "); got != "claude codex pi agy" {
		t.Errorf("Names = %q, want the primary harness first", got)
	}
	m := Machine{Home: "/home/u", GOOS: "linux", User: "u"}
	for _, a := range Adapters() {
		if _, err := host.Lookup(a.Name); err != nil {
			t.Errorf("%s is not a host adapter name: %v", a.Name, err)
		}
		if _, err := reset.Lookup(a.Name); err != nil {
			t.Errorf("%s has no process names in the reset table: %v", a.Name, err)
		}
		if len(a.Placements) == 0 || a.live == nil || a.identify == nil || len(a.Cannot) == 0 {
			t.Errorf("%s row is incomplete: %+v", a.Name, a)
		}
		if a.Supports(PlacementDir) != (a.Env != "") || a.Supports(PlacementDir) != (a.DefaultDir(m.Home) != "") {
			t.Errorf("%s: a directory placement needs a variable and a default directory", a.Name)
		}
		if a.Supports(PlacementDir) && !strings.HasPrefix(a.AccountDir(m.Home, "work"), a.DefaultDir(m.Home)+"-") {
			t.Errorf("%s account dir %q is not beside %q", a.Name, a.AccountDir(m.Home, "work"), a.DefaultDir(m.Home))
		}
		seen := map[string]bool{}
		for _, s := range a.Share {
			if seen[s.Path] || s.Source == "" || s.Path == "" {
				t.Errorf("%s share %+v is repeated or has no source", a.Name, s)
			}
			seen[s.Path] = true
		}
		if loc, err := a.Live(m, ""); err != nil || loc.Zero() {
			t.Errorf("%s default login place = %v, %v", a.Name, loc, err)
		}
	}
}

func TestLiveLocations(t *testing.T) {
	home := "/Users/u"
	tests := []struct {
		harness, goos, dir string
		want               Location
	}{
		{"claude", "darwin", "", Location{Key: secret.Key{Service: "Claude Code-credentials", Account: "tester"}}},
		{"claude", "darwin", "/Users/test/.claude-work", Location{Key: secret.Key{Service: "Claude Code-credentials-03abf0ee", Account: "tester"}}},
		{"claude", "linux", "", Location{File: filepath.Join(home, ".claude", ".credentials.json")}},
		{"claude", "windows", "/w", Location{File: filepath.Join("/w", ".credentials.json")}},
		{"pi", "linux", "", Location{File: filepath.Join(home, ".pi", "agent", "auth.json")}},
		{"agy", "darwin", "", Location{Key: secret.Key{Service: "gemini", Account: "antigravity"}}},
		{"agy", "windows", "", Location{Key: secret.Key{Service: "gemini", Account: "antigravity"}}},
	}
	for _, test := range tests {
		a, _ := Lookup(test.harness)
		got, err := a.Live(Machine{Home: home, GOOS: test.goos, User: "tester"}, test.dir)
		if err != nil || got != test.want {
			t.Errorf("%s on %s in %q = %+v, %v; want %+v", test.harness, test.goos, test.dir, got, err, test.want)
		}
	}
}

func TestLookupIsForgiving(t *testing.T) {
	for _, name := range []string{"claude", " Claude ", "CODEX", "agy"} {
		if _, err := Lookup(name); err != nil {
			t.Errorf("Lookup(%q) = %v", name, err)
		}
	}
	_, err := Lookup("cluade")
	shaped(t, err, `unknown account harness "cluade"`, "claude")
	if !strings.Contains(err.Error(), "claude, codex, pi, agy") {
		t.Errorf("error does not list the harnesses: %v", err)
	}
}

func TestEnumsParse(t *testing.T) {
	for _, check := range []func() error{
		func() error { _, err := ParsePlacement(" Slot "); return err },
		func() error { _, err := ParseShareMode("always"); return err },
		func() error { _, err := ParseCategory("runtime"); return err },
		func() error { _, err := ParseScope("EVERYWHERE"); return err },
		func() error { _, err := ParseSource("passthrough"); return err },
		func() error { _, err := ParseLoginState("parked"); return err },
		func() error { _, err := ParseLinkKind("junction"); return err },
	} {
		if err := check(); err != nil {
			t.Error(err)
		}
	}
	_, err := ParseScope("evrywhere")
	shaped(t, err, `unknown account scope "evrywhere"`, "everywhere")
}

func TestCodexLoginPlace(t *testing.T) {
	tests := []struct {
		name, config string
		authFile     bool
		wantFile     bool
		hint         string
	}{
		{"no config", "", false, true, ""},
		{"file", `cli_auth_credentials_store = "file"`, false, true, ""},
		{"auto with a file", "cli_auth_credentials_store = 'auto' # comment", true, true, ""},
		{"auto without a file", `cli_auth_credentials_store = "auto"`, false, false, `cli_auth_credentials_store = "file"`},
		{"keyring", "model = \"x\"\ncli_auth_credentials_store = \"keyring\"\n[profiles.a]", false, false, `cli_auth_credentials_store = "file"`},
		{"in a table is not top-level", "[profiles.a]\ncli_auth_credentials_store = \"keyring\"", false, true, ""},
		{"ephemeral", `cli_auth_credentials_store = "ephemeral"`, false, false, "sign in again"},
		{"unknown value", `cli_auth_credentials_store = "vault"`, false, false, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newBed(t, "linux")
			if test.config != "" {
				b.write(".codex/config.toml", test.config)
			}
			if test.authFile {
				b.write(".codex/auth.json", "{}")
			}
			a, _ := Lookup("codex")
			loc, err := a.Live(b.m.Machine(), "")
			if test.wantFile {
				if err != nil || loc.File != b.path(".codex/auth.json") {
					t.Errorf("place = %+v, %v", loc, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("place = %+v, want an error", loc)
			}
			if test.hint != "" {
				shaped(t, err, "cannot move the Codex login", test.hint)
			}
		})
	}
}

func TestMountPointBuffer(t *testing.T) {
	target := `C:\Users\u\.claude\rules`
	buffer := mountPointBuffer(target)
	le := binary.LittleEndian
	substitute := `\??\` + target
	if le.Uint32(buffer) != reparseMountPoint || int(le.Uint16(buffer[4:])) != len(buffer)-8 {
		t.Fatalf("header = % x", buffer[:8])
	}
	decode := func(offset, length uint16) string {
		start := 16 + int(offset)
		units := make([]uint16, length/2)
		for i := range units {
			units[i] = le.Uint16(buffer[start+2*i:])
		}
		return string(utf16.Decode(units))
	}
	if got := decode(le.Uint16(buffer[8:]), le.Uint16(buffer[10:])); got != substitute {
		t.Errorf("substitute name = %q, want %q", got, substitute)
	}
	if got := decode(le.Uint16(buffer[12:]), le.Uint16(buffer[14:])); got != target {
		t.Errorf("print name = %q, want %q", got, target)
	}
	if le.Uint16(buffer[16+2*len(substitute):]) != 0 || le.Uint16(buffer[len(buffer)-2:]) != 0 {
		t.Error("the names are not NUL-terminated")
	}
}

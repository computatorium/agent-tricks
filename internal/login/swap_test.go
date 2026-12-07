package login

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agenttricks/internal/secret"
)

const (
	defaultLogin = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-default"}}`
	workLogin    = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-work"}}`
)

var errCrash = errors.New("simulated crash")

// claudeBed has a default Claude login and a work account with its own,
// kept where Claude keeps them on goos.
type claudeBed struct {
	*bed
	slot, work Location
}

func newClaudeBed(t *testing.T, goos string) claudeBed {
	t.Helper()
	b := newBed(t, goos)
	b.write(".claude.json", `{"oauthAccount":{"emailAddress":"me@home.test","organizationType":"claude_pro"}}`)
	b.add("claude", "work")
	b.write(".claude-work/.claude.json", `{"oauthAccount":{"emailAddress":"me@work.test","organizationType":"claude_max"}}`)
	a, _ := Lookup("claude")
	c := claudeBed{bed: b}
	c.slot, _ = a.Live(b.m.Machine(), "")
	c.work, _ = a.Live(b.m.Machine(), b.path(".claude-work"))
	c.put(c.slot, defaultLogin)
	c.put(c.work, workLogin)
	return c
}

func (c claudeBed) put(l Location, login string) {
	c.t.Helper()
	if l.File != "" {
		c.write(strings.TrimPrefix(l.File, c.home+string(filepath.Separator)), login)
		return
	}
	c.store.entries[l.Key] = []byte(login)
}

func (c claudeBed) at(l Location) string {
	if l.File != "" {
		data, _ := os.ReadFile(l.File) // a missing file reads as no login
		return string(data)
	}
	return string(c.store.entries[l.Key])
}

// places counts where each login is; a login must be in exactly one.
func (c claudeBed) places(login string) int {
	n := 0
	for _, v := range c.store.entries {
		if string(v) == login {
			n++
		}
	}
	for _, l := range []Location{c.slot, c.work} {
		if l.File != "" && c.at(l) == login {
			n++
		}
	}
	return n
}

func (c claudeBed) onePlaceEach() {
	c.t.Helper()
	for _, login := range []string{defaultLogin, workLogin} {
		if n := c.places(login); n != 1 {
			c.t.Errorf("a login is in %d places, want exactly 1 (store %v)", n, keys(c.store))
		}
	}
}

func keys(f *fakeStore) []string {
	var out []string
	for k := range f.entries {
		out = append(out, k.String())
	}
	return out
}

func TestSwapEverywhereAndBack(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			c := newClaudeBed(t, goos)
			ctx := context.Background()
			used, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere)
			if err != nil || !used.Swapped {
				t.Fatalf("use everywhere = %+v, %v", used, err)
			}
			parked := Location{Key: ParkedKey("claude", "default")}
			if c.at(c.slot) != workLogin || c.at(c.work) != "" || c.at(parked) != defaultLogin {
				t.Errorf("after the switch: slot %q, work %q, parked %q", c.at(c.slot), c.at(c.work), c.at(parked))
			}
			c.onePlaceEach()
			r := c.registry()
			if r.Everywhere["claude"] != "work" || r.Current["claude"] != "work" {
				t.Errorf("registry = %+v", r)
			}
			if def, _ := r.find("claude", DefaultID); !def.Parked {
				t.Error("the default login is not marked parked")
			}
			if set, unset := c.m.Env("claude"); set != nil || len(unset) != 1 {
				t.Errorf("Env for the account everywhere = %v, %v; it runs where its login now is", set, unset)
			}
			if !strings.HasPrefix(c.store.labels[parked.Key], "ax: parked claude login") {
				t.Errorf("parked label = %q", c.store.labels[parked.Key])
			}

			if _, err := c.m.Use(ctx, "claude", "default", ScopeEverywhere); err != nil {
				t.Fatal(err)
			}
			if c.at(c.slot) != defaultLogin || c.at(c.work) != workLogin || c.at(parked) != "" {
				t.Errorf("after switching back: slot %q, work %q, parked %q", c.at(c.slot), c.at(c.work), c.at(parked))
			}
			c.onePlaceEach()
			if r := c.registry(); len(r.Everywhere) != 0 {
				t.Errorf("everywhere = %v", r.Everywhere)
			}
			if _, pending, _ := c.m.loadJournal("claude"); pending {
				t.Error("the journal was left behind")
			}
		})
	}
}

func TestSwapCrashAtEveryStep(t *testing.T) {
	for _, direction := range []string{"work", "default"} {
		for _, point := range crashPoints {
			t.Run(direction+"/"+point, func(t *testing.T) {
				c := newClaudeBed(t, "darwin")
				ctx := context.Background()
				if direction == "default" {
					if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); err != nil {
						t.Fatal(err)
					}
				}
				before := c.registry().occupant("claude")
				c.m.crash = func(at string) error {
					if at == point {
						return errCrash
					}
					return nil
				}
				if _, err := c.m.Use(ctx, "claude", direction, ScopeEverywhere); !errors.Is(err, errCrash) {
					t.Fatalf("use = %v, want the crash at %s", err, point)
				}
				c.m.crash = nil
				// Mid-switch a login may sit in two places, since it is
				// written before its old copy goes; recovery ends that.
				if c.places(defaultLogin) == 0 || c.places(workLogin) == 0 {
					t.Fatal("the crash lost a login")
				}
				if err := c.m.Recover(ctx); err != nil {
					t.Fatalf("recover: %v", err)
				}
				c.onePlaceEach()
				if _, pending, _ := c.m.loadJournal("claude"); pending {
					t.Error("recovery left the journal")
				}
				occupant := c.registry().occupant("claude")
				if occupant != before && occupant != direction {
					t.Errorf("occupant = %q", occupant)
				}
				want := map[string]string{"work": workLogin, DefaultID: defaultLogin}[occupant]
				if c.at(c.slot) != want {
					t.Errorf("the registry says %s is everywhere but the default place holds the other login", occupant)
				}
				if _, err := c.m.Use(ctx, "claude", direction, ScopeEverywhere); err != nil {
					t.Fatalf("switching after recovery: %v", err)
				}
				c.onePlaceEach()
				if c.at(c.slot) != map[string]string{"work": workLogin, DefaultID: defaultLogin}[direction] {
					t.Error("the switch after recovery did not finish")
				}
			})
		}
	}
}

func TestAliasAndFailedProcessProbePreserveCredentials(t *testing.T) {
	ctx := t.Context()
	for _, reason := range []string{"alias", "missing probe", "timed out probe"} {
		for _, recovering := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/recover=%t", reason, recovering), func(t *testing.T) {
				c := newClaudeBed(t, "linux")
				alias := c.path("alias")
				source := c.work
				if reason == "alias" {
					for _, dir := range []string{filepath.Dir(c.work.File), filepath.Dir(c.slot.File)} {
						if err := os.Symlink(dir, alias); err != nil {
							t.Skip(err)
						}
						if _, err := c.m.Add(ctx, AddRequest{Harness: "claude", Name: "duplicate", Adopt: alias}); err == nil {
							t.Fatal("adopted alias")
						}
						if err := os.Remove(alias); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Symlink(filepath.Dir(c.slot.File), alias); err != nil {
						t.Fatal(err)
					}
					source.File = filepath.Join(alias, filepath.Base(c.slot.File))
					if err := c.m.update(func(r *Registry) error { a, _ := r.find("claude", "work"); a.Dir = alias; r.put(a); return nil }); err != nil {
						t.Fatal(err)
					}
				} else {
					probeErr := error(os.ErrNotExist)
					if reason == "timed out probe" {
						probeErr = context.DeadlineExceeded
					}
					c.m.run = func(context.Context, []string) ([]byte, error) { return nil, probeErr }
				}
				before := c.registry()
				var err error
				if recovering {
					j := journal{Harness: "claude", From: DefaultID, To: "work", Slot: c.slot, Source: source, Park: Location{Key: ParkedKey("claude", DefaultID)}, Step: stepRestored}
					if err := c.m.saveJournal(j); err != nil {
						t.Fatal(err)
					}
					err = c.m.Recover(ctx)
				} else {
					_, err = c.m.Use(ctx, "claude", "work", ScopeEverywhere)
				}
				if err == nil || c.at(c.slot) != defaultLogin || c.at(c.work) != workLogin || len(c.store.entries) != 0 || !reflect.DeepEqual(c.registry(), before) {
					t.Fatalf("refusal changed account state: %v", err)
				}
				if _, pending, err := c.m.loadJournal("claude"); err != nil || pending != recovering {
					t.Errorf("journal pending %v: %v", pending, err)
				}
			})
		}
	}
}

func TestSwapRefusals(t *testing.T) {
	c := newClaudeBed(t, "linux")
	ctx := context.Background()
	c.running["claude"] = true
	_, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere)
	shaped(t, err, "cannot switch Claude Code login: claude is running and would write its old login back",
		"quit claude, then ax account use claude work --everywhere")
	c.running["claude"] = false
	if c.at(c.slot) != defaultLogin || c.at(c.work) != workLogin {
		t.Error("a refused switch moved a login")
	}

	c.add("claude", "fresh")
	_, err = c.m.Use(ctx, "claude", "fresh", ScopeEverywhere)
	shaped(t, err, "fresh is not signed in", "ax account login claude fresh")
	if _, pending, _ := c.m.loadJournal("claude"); pending || c.at(c.slot) != defaultLogin {
		t.Error("a switch to an account without a login started")
	}
	if r := c.registry(); r.Current["claude"] != "" {
		t.Errorf("a failed switch changed the choice: %v", r.Current)
	}
}

// An account whose own place holds a new login gets its old one parked: a
// login is never written over.
func TestSwapNeverOverwritesALogin(t *testing.T) {
	c := newClaudeBed(t, "darwin")
	ctx := context.Background()
	if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	const again = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-again"}}`
	c.put(c.work, again)
	if _, err := c.m.Use(ctx, "claude", "default", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	if c.at(c.work) != again || c.at(Location{Key: ParkedKey("claude", "work")}) != workLogin {
		t.Errorf("work = %q, parked = %q", c.at(c.work), c.at(Location{Key: ParkedKey("claude", "work")}))
	}
	listed, err := c.m.List("claude")
	if err != nil || listed[1].Login != LoginParked || listed[0].Login != LoginSignedIn {
		t.Errorf("list = %+v, %v", listed, err)
	}
}

func TestAntigravitySwitchesInPlace(t *testing.T) {
	b := newBed(t, "darwin")
	ctx := context.Background()
	slot := secret.Key{Service: "gemini", Account: "antigravity"}
	b.store.entries[slot] = []byte("agy-SENTINEL-home")
	added, err := b.m.Add(ctx, AddRequest{Harness: "agy", Name: "Work"})
	if err != nil || added.Login != nil || added.Account.Dir != "" {
		t.Fatalf("add = %+v, %v", added, err)
	}
	if _, ok := b.store.entries[slot]; ok || string(b.store.entries[ParkedKey("agy", "default")]) != "agy-SENTINEL-home" {
		t.Fatalf("add did not park the signed-in login: %v", keys(b.store))
	}
	b.store.entries[slot] = []byte("agy-SENTINEL-work") // the user signs in from agy
	listed, err := b.m.List("agy")
	if err != nil || !listed[1].Everywhere || listed[1].Login != LoginUnknown || listed[0].Login != LoginParked {
		t.Errorf("list = %+v, %v", listed, err)
	}
	if _, err := b.m.Use(ctx, "agy", "default", ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if string(b.store.entries[slot]) != "agy-SENTINEL-home" || string(b.store.entries[ParkedKey("agy", "work")]) != "agy-SENTINEL-work" {
		t.Errorf("store = %v", keys(b.store))
	}
	if _, ok := b.store.entries[ParkedKey("agy", "default")]; ok {
		t.Error("the restored login is still parked")
	}
	b.running["agy"] = true
	_, err = b.m.Use(ctx, "agy", "work", ScopeGlobal)
	shaped(t, err, "cannot switch Antigravity CLI login: agy is running and would write its old login back", "quit agy, then ax account use agy work")
	b.running["agy"] = false
	if _, err := b.m.Use(ctx, "agy", "work", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	if string(b.store.entries[slot]) != "agy-SENTINEL-work" {
		t.Error("switching to work did not restore its login")
	}
	removal, err := b.m.Remove(ctx, RemoveRequest{Harness: "agy", Name: "default", Apply: true})
	if err == nil {
		t.Errorf("removed the default account: %+v", removal)
	}
}

// Nothing ax writes or prints holds a login: not the registry, receipts,
// journal, listings, status or errors.
func TestNoSecretInFilesOrOutput(t *testing.T) {
	c := newClaudeBed(t, "darwin")
	ctx := context.Background()
	c.m.crash = func(at string) error {
		if at == "slot-written" {
			return errCrash
		}
		return nil
	}
	_, crashErr := c.m.Use(ctx, "claude", "work", ScopeEverywhere)
	c.m.crash = nil
	status, statusErr := c.m.Status("")
	if statusErr != nil || !status[0].Pending {
		t.Errorf("status = %+v, %v; want the interrupted switch shown", status, statusErr)
	}
	for _, root := range []string{c.path("config"), c.path("state")} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), "SENTINEL") {
				t.Errorf("%s holds a login", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := c.m.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	listed, listErr := c.m.List("")
	c.running["claude"] = true
	_, runningErr := c.m.Use(ctx, "claude", "default", ScopeEverywhere)
	noSecret(t, "SENTINEL", status, listed, crashErr, runningErr, listErr)
}

func TestIdentityLabels(t *testing.T) {
	b := newBed(t, "linux")
	b.write(".claude.json", `{"oauthAccount":{"emailAddress":"a@b.test","organizationType":"claude_max","organizationRateLimitTier":"default_claude_max_20x"}}`)
	// header.payload.signature, the payload claims base64url-encoded without padding.
	b.write(".codex/auth.json", `{"tokens":{"access_token":"SENTINEL","id_token":"e30.eyJlbWFpbCI6ImNAZC50ZXN0IiwiaHR0cHM6Ly9hcGkub3BlbmFpLmNvbS9hdXRoIjp7ImNoYXRncHRfcGxhbl90eXBlIjoicGx1cyJ9fQ.sig"}}`)
	b.write(".pi/agent/auth.json", `{"openai":{"key":"SENTINEL"},"anthropic":{}}`)
	b.write(".codex-api/auth.json", `{"OPENAI_API_KEY":"SENTINEL"}`)
	m := b.m.Machine()
	tests := []struct {
		harness, dir string
		want         Identity
	}{
		{"claude", "", Identity{Email: "a@b.test", Plan: "ultra"}},
		{"codex", "", Identity{Email: "c@d.test", Plan: "plus"}},
		{"codex", b.path(".codex-api"), Identity{Plan: "api key"}},
		{"pi", "", Identity{Providers: []string{"anthropic", "openai"}}},
		{"agy", "", Identity{}},
		{"claude", b.path("nowhere"), Identity{}},
	}
	for _, test := range tests {
		a, _ := Lookup(test.harness)
		got := a.Identify(m, test.dir)
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s %q identity = %+v, want %+v", test.harness, test.dir, got, test.want)
		}
		noSecret(t, "SENTINEL", got)
	}
	if DefaultNickname(Identity{Email: "jane.doe@x.test"}) != "jane.doe" {
		t.Error("DefaultNickname")
	}
}

type forbiddenCredentialStore struct{ t *testing.T }

func (s forbiddenCredentialStore) Get(context.Context, secret.Key) (secret.Secret, error) {
	s.t.Error("offline switch attempted to read a credential")
	return secret.Secret{}, secret.ErrNotFound
}

func (s forbiddenCredentialStore) Put(context.Context, secret.Key, secret.Secret, string) error {
	s.t.Error("offline switch attempted to write a credential")
	return errors.New("unexpected credential write")
}

func (s forbiddenCredentialStore) Delete(context.Context, secret.Key) error {
	s.t.Error("offline switch attempted to delete a credential")
	return errors.New("unexpected credential deletion")
}

func TestOfflineUseRejectsCredentialSwapsAndAllowsDirectoryChoice(t *testing.T) {
	b := newClaudeBed(t, "darwin")
	ctx := context.Background()
	b.store.entries[secret.Key{Service: "gemini", Account: "antigravity"}] = []byte("test-login")
	if _, err := b.m.Add(ctx, AddRequest{Harness: "agy", Name: "Work"}); err != nil {
		t.Fatal(err)
	}
	b.m.store = forbiddenCredentialStore{t}
	b.m.offline = true
	for _, tc := range []struct {
		harness, account, display string
		scope                     Scope
	}{
		{"agy", "default", "Antigravity CLI", ScopeGlobal},
		{"agy", "default", "Antigravity CLI", ScopeEverywhere},
		{"claude", "work", "Claude Code", ScopeEverywhere},
	} {
		_, err := b.m.Use(ctx, tc.harness, tc.account, tc.scope)
		shaped(t, err, "cannot switch the default "+tc.display+" login: offline mode cannot access credentials",
			"ax account use "+tc.harness+" "+tc.account+" --everywhere")
	}
	used, err := b.m.Use(ctx, "claude", "work", ScopeGlobal)
	if err != nil || used.Swapped || used.Account.ID != "work" {
		t.Fatalf("offline directory choice = %+v, %v", used, err)
	}
}

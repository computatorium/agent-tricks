package login

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/secret"
)

// A switch stopped once the occupant's login was parked must come back whole
// through uninstall: recovery finishes it, and only then is the registry read.
func TestTeardownAfterACrashAtParkedPutsTheDefaultLoginBack(t *testing.T) {
	c := newClaudeBed(t, "darwin")
	ctx := context.Background()
	c.m.crash = func(at string) error {
		if at == "parked" {
			return errCrash
		}
		return nil
	}
	if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); !errors.Is(err, errCrash) {
		t.Fatalf("use = %v, want the crash", err)
	}
	c.m.crash = nil
	done, err := c.m.Teardown(ctx, TeardownRequest{Apply: true})
	if err != nil {
		t.Fatalf("teardown: %v", err)
	}
	if !done.Recover || !done.Applied {
		t.Errorf("teardown = %+v, want the recovery reported", done)
	}
	if c.at(c.slot) != defaultLogin || c.at(c.work) != workLogin {
		t.Errorf("slot %q, work %q: a login was lost", c.at(c.slot), c.at(c.work))
	}
	for k := range c.store.entries {
		if k.Service == secret.OwnService {
			t.Errorf("%s is left in the store", k)
		}
	}
}

// After a restore failed the user kept working from the default place, so
// the login there is newer than the parked copy; recovery keeps the newer.
func TestRecoveryKeepsTheLoginThatChangedInTheDefaultPlace(t *testing.T) {
	c := newClaudeBed(t, "linux")
	ctx := context.Background()
	c.m.crash = func(at string) error {
		if at == "parked" {
			return errCrash
		}
		return nil
	}
	if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); !errors.Is(err, errCrash) {
		t.Fatalf("use = %v, want the crash", err)
	}
	c.m.crash = nil
	const rotated = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-default-rotated"}}`
	c.put(c.slot, rotated)
	if err := c.m.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if got := c.at(Location{Key: ParkedKey("claude", DefaultID)}); got != rotated {
		t.Errorf("parked = %q, want the login the default place held last", got)
	}
	if _, err := c.m.Use(ctx, "claude", "default", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	if c.at(c.slot) != rotated || c.at(c.work) != workLogin {
		t.Errorf("slot %q, work %q", c.at(c.slot), c.at(c.work))
	}
}

// A target login deleted outside ax mid-switch cannot block every account
// command: the switch ends with the default place empty to sign in there.
func TestRecoveryFinishesWhenTheTargetLoginVanished(t *testing.T) {
	c := newClaudeBed(t, "linux")
	ctx := context.Background()
	c.m.crash = func(at string) error {
		if at == "parked" {
			return errCrash
		}
		return nil
	}
	if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); !errors.Is(err, errCrash) {
		t.Fatalf("use = %v, want the crash", err)
	}
	c.m.crash = nil
	if err := os.Remove(c.work.File); err != nil {
		t.Fatal(err)
	}
	if err := c.m.Recover(ctx); err != nil {
		t.Fatalf("recover = %v", err)
	}
	if c.at(Location{Key: ParkedKey("claude", DefaultID)}) != defaultLogin || c.at(c.slot) != "" {
		t.Errorf("parked %q, slot %q", c.at(Location{Key: ParkedKey("claude", DefaultID)}), c.at(c.slot))
	}
	if r := c.registry(); r.occupant("claude") != "work" {
		t.Errorf("occupant = %q", r.occupant("claude"))
	}
}

func TestLaunchRefusesWhileASwitchIsInterrupted(t *testing.T) {
	c := newClaudeBed(t, "linux")
	c.program(c.path("bin"), "claude")
	c.m.crash = func(at string) error {
		if at == "slot-written" {
			return errCrash
		}
		return nil
	}
	if _, err := c.m.Use(context.Background(), "claude", "work", ScopeEverywhere); !errors.Is(err, errCrash) {
		t.Fatalf("use = %v, want the crash", err)
	}
	c.m.crash = nil
	_, err := c.launch(Invocation{Harness: "claude"}, "PATH="+c.path("bin"))
	shaped(t, err, "cannot start Claude Code: a switch of its default login was interrupted", "ax account status")
	if _, err := c.launch(Invocation{Harness: "codex"}, "PATH="+c.path("bin")); err != nil && strings.Contains(err.Error(), "interrupted") {
		t.Errorf("another harness's launch was refused: %v", err)
	}
	if err := c.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.launch(Invocation{Harness: "claude"}, "PATH="+c.path("bin")); err != nil {
		t.Errorf("launch after recovery = %v", err)
	}
}

// While work's login is in the default place, the default account's own
// login is parked: signing in, out or launching as default would act on
// work's.
func TestTheDefaultAccountIsRefusedWhileAnotherHoldsItsPlace(t *testing.T) {
	c := newClaudeBed(t, "linux")
	ctx := context.Background()
	c.program(c.path("bin"), "claude")
	c.env["PATH"] = c.path("bin")
	if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	const hint = "ax account use claude default --everywhere"
	_, err := c.m.SignIn("claude", "default")
	shaped(t, err, "cannot sign in to default: default's login is parked", hint)
	_, err = c.m.SignOut("claude", "default")
	shaped(t, err, "cannot sign out of default", hint)
	_, err = c.m.Use(ctx, "claude", "default", ScopeGlobal)
	shaped(t, err, "cannot use default", hint)
	_, err = c.launch(Invocation{Harness: "claude"}, "PATH="+c.path("bin"), ShellVariable("claude")+"=default")
	shaped(t, err, "cannot start Claude Code as default", hint)
	_, err = c.launch(Invocation{Harness: "claude", Account: "default"}, "PATH="+c.path("bin"))
	shaped(t, err, "cannot start Claude Code as default", hint)
	_, err = c.m.Remove(ctx, RemoveRequest{Harness: "claude", Name: "default"})
	shaped(t, err, "cannot remove the default Claude Code account", hint+", then ax account logout claude default")
	if session, err := c.m.SignIn("claude", "work"); err != nil || len(session.Unset) != 1 {
		t.Errorf("work, whose login is in the default place, signs in there: %+v, %v", session, err)
	}
	if c.at(c.slot) != workLogin {
		t.Error("a refusal moved a login")
	}
}

func TestAParkedAccountIsRefusedUntilItIsBroughtBack(t *testing.T) {
	c := newClaudeBed(t, "linux")
	ctx := context.Background()
	c.program(c.path("bin"), "claude")
	c.env["PATH"] = c.path("bin")
	if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	c.put(c.work, `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-again"}}`)
	if _, err := c.m.Use(ctx, "claude", "default", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	const hint = "ax account use claude work --everywhere"
	_, err := c.m.SignIn("claude", "work")
	shaped(t, err, "cannot sign in to work: work's login is parked", hint)
	_, err = c.launch(Invocation{Harness: "claude", Account: "work"}, "PATH="+c.path("bin"))
	shaped(t, err, "cannot start Claude Code as work", hint)
	if _, err := c.launch(Invocation{Harness: "claude"}, "PATH="+c.path("bin")); err != nil {
		t.Errorf("a launch of the account in place = %v", err)
	}
}

// With no login of the default account, switching to it everywhere leaves
// the default place empty to sign in, which is where the refusals point.
func TestSwitchingToADefaultWithoutALoginEmptiesTheDefaultPlace(t *testing.T) {
	b := newBed(t, "linux")
	ctx := context.Background()
	b.program(b.path("bin"), "claude")
	b.env["PATH"] = b.path("bin")
	b.add("claude", "work")
	b.write(".claude-work/.credentials.json", workLogin)
	if _, err := b.m.Use(ctx, "claude", "work", ScopeEverywhere); err != nil {
		t.Fatal(err)
	}
	if _, err := b.m.SignIn("claude", "default"); err == nil {
		t.Fatal("signing in as default over work's login was allowed")
	}
	if _, err := b.m.Use(ctx, "claude", "default", ScopeEverywhere); err != nil {
		t.Fatalf("use default everywhere = %v", err)
	}
	if login, ok := b.read(".claude/.credentials.json"); ok {
		t.Errorf("the default place holds %q, want it empty", login)
	}
	if login, _ := b.read(".claude-work/.credentials.json"); login != workLogin {
		t.Error("work's login did not go back to its directory")
	}
	if _, err := b.m.SignIn("claude", "default"); err != nil {
		t.Errorf("sign in to default after the switch = %v", err)
	}
}

func TestANicknameLauncherFollowsARename(t *testing.T) {
	b := newBed(t, "linux")
	b.program(b.path("bin"), "claude")
	b.add("claude", "work")
	if _, err := b.m.Rename("claude", "work", "Work Mail"); err != nil {
		t.Fatal(err)
	}
	inv, ok := ParseInvocation(b.path("shims/claude-work-mail"))
	if !ok {
		t.Fatal("claude-work-mail is not a launcher name")
	}
	got, err := b.launch(inv, "PATH="+b.path("bin"))
	if err != nil {
		t.Fatal(err)
	}
	if dir, _ := envValue(got.Env, "CLAUDE_CONFIG_DIR"); dir != b.path(".claude-work") {
		t.Errorf("claude-work-mail starts in %q", dir)
	}
	shims, err := b.m.wantedShims()
	if err != nil || !slices.ContainsFunc(shims, func(s Shim) bool { return s.Name == "claude-work-mail" }) {
		t.Errorf("launchers = %+v, %v", shims, err)
	}
}

func TestARenameThatWouldShareALauncherIsRefused(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	b.add("claude", "home")
	if _, err := b.m.Rename("claude", "work", "Office Mail"); err != nil {
		t.Fatal(err)
	}
	for _, nickname := range []string{"Office/Mail", "Work!"} {
		_, err := b.m.Rename("claude", "home", nickname)
		shaped(t, err, "cannot rename home to "+quoted(nickname), "ax account rename claude home NEW")
	}
	if account, err := b.m.Find("claude", "home"); err != nil || account.Nickname != "home" {
		t.Errorf("a refused rename changed the account: %+v, %v", account, err)
	}
}

// An Antigravity account signed in while ax holds no login of the default
// one keeps its login through uninstall; the preview says so.
func TestUninstallLeavesAnAntigravityLoginAxCannotReplace(t *testing.T) {
	b := newBed(t, "darwin")
	ctx := context.Background()
	slot := secret.Key{Service: "gemini", Account: "antigravity"}
	if _, err := b.m.Add(ctx, AddRequest{Harness: "agy", Name: "Work"}); err != nil {
		t.Fatal(err)
	}
	b.store.entries[slot] = []byte("agy-SENTINEL-work") // the user signs in from agy
	plan, err := b.m.Teardown(ctx, TeardownRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Logins) != 0 || len(plan.Restore) != 0 ||
		!slices.ContainsFunc(plan.Kept, func(k string) bool { return strings.Contains(k, "gemini / antigravity: keeps Work's") }) {
		t.Errorf("preview = %+v", plan)
	}
	if _, err := b.m.Teardown(ctx, TeardownRequest{Apply: true}); err != nil {
		t.Fatal(err)
	}
	if string(b.store.entries[slot]) != "agy-SENTINEL-work" || len(b.store.entries) != 1 {
		t.Errorf("store = %v", keys(b.store))
	}
}

// When ax holds the default Antigravity login, uninstall puts it back and
// deletes the occupant's, and the preview lists that deletion first.
func TestUninstallPreviewListsTheOccupantLoginItDeletes(t *testing.T) {
	b := newBed(t, "darwin")
	ctx := context.Background()
	slot := secret.Key{Service: "gemini", Account: "antigravity"}
	b.store.entries[slot] = []byte("agy-SENTINEL-home")
	if _, err := b.m.Add(ctx, AddRequest{Harness: "agy", Name: "Work"}); err != nil {
		t.Fatal(err)
	}
	b.store.entries[slot] = []byte("agy-SENTINEL-work")
	plan, err := b.m.Teardown(ctx, TeardownRequest{})
	if err != nil {
		t.Fatal(err)
	}
	want := Location{Key: ParkedKey("agy", "work")}.String()
	if !slices.Contains(plan.Logins, want) || !slices.Contains(plan.Restore, "agy") {
		t.Errorf("preview = %+v, want %s listed", plan, want)
	}
	if slices.Contains(plan.Logins, Location{Key: ParkedKey("agy", DefaultID)}.String()) {
		t.Errorf("the default login goes back, yet the preview deletes it: %+v", plan.Logins)
	}
	if _, err := b.m.Teardown(ctx, TeardownRequest{Apply: true}); err != nil {
		t.Fatal(err)
	}
	if string(b.store.entries[slot]) != "agy-SENTINEL-home" || len(b.store.entries) != 1 {
		t.Errorf("store = %v", keys(b.store))
	}
}

// remove --keep-dir keeps the directory with its login: a parked login goes
// back into it when nothing is signed in there, and is said to be deleted
// when something is.
func TestRemoveKeepDirKeepsAParkedLogin(t *testing.T) {
	for _, signedInAgain := range []bool{false, true} {
		c := newClaudeBed(t, "linux")
		ctx := context.Background()
		if _, err := c.m.Use(ctx, "claude", "work", ScopeEverywhere); err != nil {
			t.Fatal(err)
		}
		const again = `{"claudeAiOauth":{"accessToken":"sk-SENTINEL-again"}}`
		c.put(c.work, again)
		if _, err := c.m.Use(ctx, "claude", "default", ScopeEverywhere); err != nil {
			t.Fatal(err)
		}
		if !signedInAgain {
			if err := os.Remove(c.work.File); err != nil {
				t.Fatal(err)
			}
		}
		parked := Location{Key: ParkedKey("claude", "work")}
		plan, err := c.m.Remove(ctx, RemoveRequest{Harness: "claude", Name: "work", KeepDir: true})
		if err != nil {
			t.Fatal(err)
		}
		deleted := slices.Contains(plan.Logins, parked.String())
		if deleted != signedInAgain {
			t.Errorf("signed in again %v: preview logins %v, kept %v", signedInAgain, plan.Logins, plan.Kept)
		}
		if _, err := c.m.Remove(ctx, RemoveRequest{Harness: "claude", Name: "work", KeepDir: true, Apply: true}); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: workLogin, true: again}[signedInAgain]
		if c.at(c.work) != want || c.at(parked) != "" {
			t.Errorf("signed in again %v: work %q, parked %q", signedInAgain, c.at(c.work), c.at(parked))
		}
	}
}

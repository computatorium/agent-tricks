package awake

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const pmsetOn, pmsetOff = "SleepDisabled\t\t1\n", "SleepDisabled\t\t0\n"

func elevated(targets ...Target) Config {
	c := cfg(targets...)
	c.Elevate = true
	return c
}

func ranSudo(f *fake) bool {
	return slices.ContainsFunc(f.ran, func(argv []string) bool { return argv[0] == "sudo" })
}

func legacyMacLid(t *testing.T, f *fake, value string) {
	t.Helper()
	if err := f.m.save(record{Owners: []Owner{{Name: "session:a"}}, Restore: [][]string{{"sudo", "pmset", "-a", "disablesleep", value}}}); err != nil {
		t.Fatal(err)
	}
}

func TestHookReleaseNeverRunsSudoAndSaysWhatToRun(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	legacyMacLid(t, f, "0")
	f.ran = nil
	if err := f.m.Release(ctx, "session:a"); err != nil {
		t.Fatal(err)
	}
	if ranSudo(f) {
		t.Fatalf("a background release ran sudo: %q", f.ran)
	}
	st, _ := f.m.Status(ctx)
	if len(st.Pending) != 1 || !strings.Contains(st.Pending[0], "sudo pmset -a disablesleep 0") {
		t.Errorf("pending = %v", st.Pending)
	}
	if err := f.m.Off(ctx); err != nil || !ranSudo(f) {
		t.Fatalf("foreground off: %v, ran %q", err, f.ran)
	}
}

func TestMacLidNeverChangesPersistentSleepSettings(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	c := elevated(TargetLid)
	c.Timeout = time.Hour
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, c); !errors.Is(err, errors.ErrUnsupported) || f.spawned != 0 {
		t.Fatalf("lid-only request: %v, holders %d", err, f.spawned)
	}
	c.Targets = append(c.Targets, TargetIdle)
	c.Power = PowerAC
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, c); err != nil {
		t.Fatal(err)
	}
	h := holder{m: f.m}
	h.tick(ctx)
	f.power.OnBattery = true
	h.tick(ctx)
	h.stop()
	f.now = f.now.Add(2 * time.Hour)
	h.tick(ctx)
	if ranSudo(f) {
		t.Errorf("changed persistent sleep settings: %v", f.ran)
	}
}

func TestRestoreStaysRecordedUntilTheSettingReadsBackRestored(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	legacyMacLid(t, f, "0")
	f.m.Output = func(context.Context, []string) ([]byte, error) { return []byte(pmsetOn), nil } // still disabled
	err := f.m.Off(ctx)
	if err == nil || !strings.Contains(err.Error(), "sudo pmset -a disablesleep 0") {
		t.Fatalf("off error = %v, want the exact command", err)
	}
	if st, _ := f.m.Status(ctx); len(st.Pending) != 1 {
		t.Errorf("pending = %v; record must stay until confirmed", st.Pending)
	}
	f.m.Output = func(context.Context, []string) ([]byte, error) { return []byte(pmsetOff), nil }
	if err := f.m.Off(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreKeepsSleepDisabledWhenItWasAlreadyOn(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	f.m.Output = func(context.Context, []string) ([]byte, error) { return []byte(pmsetOn), nil }
	legacyMacLid(t, f, "1")
	f.ran = nil
	f.m.Off(ctx)
	if len(f.ran) != 1 || f.ran[0][len(f.ran[0])-1] != "1" {
		t.Errorf("restore ran %q, want disablesleep back to its earlier 1", f.ran)
	}
}

func TestSecondAcquireWithOtherTargetsRestartsTheInhibitor(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	f.m.Has = has("systemd-inhibit")
	f.m.Acquire(ctx, Owner{Name: "a"}, cfg(TargetIdle))
	h := &holder{m: f.m}
	h.tick(ctx)
	f.m.Acquire(ctx, Owner{Name: "b"}, cfg(TargetIdle, TargetSleep))
	h.tick(ctx)
	if len(f.started) != 2 || f.stopped != 1 {
		t.Fatalf("started %d stopped %d, want a restart for the new targets", len(f.started), f.stopped)
	}
	if !strings.Contains(strings.Join(f.started[1], " "), "idle:sleep") {
		t.Errorf("restarted with %q", f.started[1])
	}
	if st, _ := f.m.Status(ctx); !slices.Equal(st.Targets, []Target{TargetIdle, TargetSleep}) {
		t.Errorf("status targets = %v", st.Targets)
	}
}

func TestOwnersKeepTheirOwnTargetsAndPowerPolicy(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		ctx := t.Context()
		f := newFake(t, PlatformDarwin)
		display := cfg(TargetDisplay)
		display.Power = PowerAC
		idle := cfg(TargetIdle)
		acquire := func(name string, c Config) {
			t.Helper()
			if err := f.m.Acquire(ctx, Owner{Name: name}, c); err != nil {
				t.Fatal(err)
			}
		}
		if reverse {
			acquire("hook", idle)
			acquire("manual", display)
		} else {
			acquire("manual", display)
			acquire("hook", idle)
		}
		h := holder{m: f.m}
		check := func(want []Target, flags []string) {
			t.Helper()
			if _, err := h.tick(ctx); err != nil {
				t.Fatal(err)
			}
			st, err := f.m.Status(ctx)
			if err != nil || !slices.Equal(st.Targets, want) {
				t.Fatalf("targets %v, want %v (%v)", st.Targets, want, err)
			}
			got := f.started[len(f.started)-1]
			if !slices.Equal(got[1:len(got)-2], flags) {
				t.Errorf("caffeinate %v, want %v", got, flags)
			}
		}
		check([]Target{TargetIdle, TargetDisplay}, []string{"-i", "-d"})
		f.power.OnBattery = true
		check([]Target{TargetIdle}, []string{"-i"})
		f.power.OnBattery = false
		check([]Target{TargetIdle, TargetDisplay}, []string{"-i", "-d"})
		if err := f.m.Release(ctx, "hook"); err != nil {
			t.Fatal(err)
		}
		check([]Target{TargetDisplay}, []string{"-d"})
	}
}

func TestLegacyOwnerPolicySurvivesOtherOwnerExpiry(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	if err := f.m.save(record{Owners: []Owner{{Name: "manual", Since: f.now}}, Config: cfg(TargetDisplay)}); err != nil {
		t.Fatal(err)
	}
	f.alive[91] = true
	for _, owner := range []Owner{{Name: "hook", PID: 91}, {Name: "hook", Until: f.now.Add(time.Minute)}} {
		if err := f.m.Acquire(ctx, owner, cfg(TargetIdle)); err != nil {
			t.Fatal(err)
		}
		if owner.PID != 0 {
			f.alive[91] = false
		} else {
			f.now = f.now.Add(2 * time.Minute)
		}
		if _, err := (&holder{m: f.m}).tick(ctx); err != nil {
			t.Fatal(err)
		}
		st, err := f.m.Status(ctx)
		if err != nil || !slices.Equal(st.Targets, []Target{TargetDisplay}) {
			t.Fatalf("remaining targets %v, %v", st.Targets, err)
		}
	}
}

func TestStatusRightAfterAcquireReportsTheHold(t *testing.T) {
	f := newFake(t, PlatformLinux)
	f.m.Acquire(t.Context(), Owner{Name: "manual"}, cfg(TargetIdle))
	if st, _ := f.m.Status(t.Context()); !st.Held {
		t.Errorf("status before the holder's first pass = %+v, want held", st)
	}
}

func TestUnsupportedPlatformIsAnErrorWrappingErrUnsupported(t *testing.T) {
	f := newFake(t, Platform("plan9"))
	err := f.m.Acquire(t.Context(), Owner{Name: "manual"}, cfg(TargetIdle))
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("error = %v", err)
	}
	if f.spawned != 0 {
		t.Error("holder started on an unsupported platform")
	}
}

func TestGnomeIdleIsHeldThroughTheSessionManagerToo(t *testing.T) {
	plan := BuildPlan(PlatformLinux, []Target{TargetIdle}, PlanOptions{HolderPID: 3, Reason: "r", Has: has("systemd-inhibit", "gnome-session-inhibit")})
	if len(plan.Inhibitors) != 2 || plan.Inhibitors[1][0] != "gnome-session-inhibit" {
		t.Errorf("inhibitors = %q", plan.Inhibitors)
	}
}

func TestTargetsWithNoEffectAreNotReportedHeld(t *testing.T) {
	win := BuildPlan(PlatformWindows, []Target{TargetSleep}, PlanOptions{})
	if !slices.Equal(win.Unsupported, []Target{TargetSleep}) || win.ExecState != 0 {
		t.Errorf("windows sleep plan = %+v", win)
	}
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	f.m.Acquire(ctx, Owner{Name: "manual"}, cfg(TargetSleep, TargetIdle))
	f.power = PowerState{OnBattery: true, Percent: 60}
	(&holder{m: f.m}).tick(ctx)
	st, _ := f.m.Status(ctx)
	if slices.Contains(st.Targets, TargetSleep) || !slices.Contains(st.Targets, TargetIdle) || len(st.Notes) == 0 {
		t.Errorf("on battery: targets %v notes %v", st.Targets, st.Notes)
	}
}

func TestOwnerHelpers(t *testing.T) {
	now := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	if o := SessionOwner("session:x", now); !o.Until.Equal(now.Add(SessionTTL)) {
		t.Errorf("session owner = %+v", o)
	}
	if o := RunOwner("r1", 55, now); o.Name != "run:r1" || o.PID != 55 || o.Name != RunOwnerName("r1") {
		t.Errorf("run owner = %+v", o)
	}
}

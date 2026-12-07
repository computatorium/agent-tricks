package awake

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func has(names ...string) func(string) bool {
	return func(name string) bool { return slices.Contains(names, name) }
}

func TestBuildPlanCommandsPerPlatform(t *testing.T) {
	all := Targets()
	tests := []struct {
		name      string
		platform  Platform
		targets   []Target
		opts      PlanOptions
		argv      [][]string
		flags     uint32
		unsup     []Target
		changeLid bool
	}{
		{"darwin idle", PlatformDarwin, []Target{TargetIdle}, PlanOptions{HolderPID: 7}, [][]string{{"caffeinate", "-i", "-w", "7"}}, 0, nil, false},
		{"darwin all without elevation", PlatformDarwin, all, PlanOptions{HolderPID: 7},
			[][]string{{"caffeinate", "-i", "-d", "-m", "-s", "-w", "7"}}, 0, []Target{TargetLid}, false},
		{"darwin lid elevated", PlatformDarwin, []Target{TargetLid}, PlanOptions{HolderPID: 7, Elevate: true}, nil, 0, []Target{TargetLid}, false},
		{"linux systemd", PlatformLinux, all, PlanOptions{HolderPID: 9, Reason: "why", Has: has("systemd-inhibit")},
			[][]string{{"systemd-inhibit", "--what=idle:sleep:handle-lid-switch", "--who=ax", "--why=why", "--mode=block", "sh", "-c", watchHolder, "ax-awake", "9"}}, 0, []Target{TargetDisk}, false},
		{"linux gnome only", PlatformLinux, []Target{TargetDisplay, TargetSleep, TargetLid}, PlanOptions{HolderPID: 9, Reason: "why", Has: has("gnome-session-inhibit")},
			[][]string{{"gnome-session-inhibit", "--inhibit", "idle:suspend", "--reason", "why", "sh", "-c", watchHolder, "ax-awake", "9"}}, 0, []Target{TargetLid}, false},
		{"linux nothing installed", PlatformLinux, []Target{TargetIdle}, PlanOptions{Has: has()}, nil, 0, []Target{TargetIdle}, false},
		{"windows idle display", PlatformWindows, []Target{TargetIdle, TargetDisplay, TargetDisk}, PlanOptions{}, nil,
			esContinuous | esSystemRequired | esDisplayRequired, []Target{TargetDisk}, false},
		{"windows lid", PlatformWindows, []Target{TargetLid}, PlanOptions{Elevate: true}, nil, 0, nil, true},
		{"windows lid refused", PlatformWindows, []Target{TargetLid}, PlanOptions{}, nil, 0, []Target{TargetLid}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := BuildPlan(tt.platform, tt.targets, tt.opts)
			if !reflect.DeepEqual(plan.Inhibitors, tt.argv) {
				t.Errorf("inhibitors = %q, want %q", plan.Inhibitors, tt.argv)
			}
			if plan.ExecState != tt.flags {
				t.Errorf("exec state = %#x, want %#x", plan.ExecState, tt.flags)
			}
			if !reflect.DeepEqual(plan.Unsupported, tt.unsup) {
				t.Errorf("unsupported = %v, want %v", plan.Unsupported, tt.unsup)
			}
			if plan.ChangeLid != tt.changeLid {
				t.Errorf("change lid = %v, want %v", plan.ChangeLid, tt.changeLid)
			}
			if len(plan.Unsupported) != len(plan.Notes) {
				t.Errorf("every unsupported target needs a note: %v vs %v", plan.Unsupported, plan.Notes)
			}
		})
	}
}

func TestParsers(t *testing.T) {
	if _, err := ParseTargets("idle,bogus"); err == nil || !strings.Contains(err.Error(), "idle") {
		t.Errorf("ParseTargets error should list valid values: %v", err)
	}
	if got, err := ParsePower(" AC "); err != nil || got != PowerAC {
		t.Errorf("ParsePower = %v, %v", got, err)
	}
	if _, err := ParsePlatform("plan9"); err == nil {
		t.Error("ParsePlatform accepted plan9")
	}
	pm, err := parsePmset("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t41%; discharging; 3:10 remaining")
	if err != nil || !pm.OnBattery || pm.Percent != 41 {
		t.Errorf("pmset battery = %+v, %v", pm, err)
	}
	pm, err = parsePmset("Now drawing from 'AC Power'\n -InternalBattery-0\t100%; charged")
	if err != nil || pm.OnBattery || pm.Percent != 100 {
		t.Errorf("pmset ac = %+v, %v", pm, err)
	}
	if _, err := parsePmset("garbage"); err == nil {
		t.Error("pmset garbage accepted")
	}
	ac, dc, err := parseLidIndexes("GUID...\n  Current AC Power Setting Index: 0x00000001\n  Current DC Power Setting Index: 0x00000002\n")
	if err != nil || ac != "1" || dc != "2" {
		t.Errorf("lid indexes = %q %q %v", ac, dc, err)
	}
}

func TestReadSysfs(t *testing.T) {
	root := t.TempDir()
	write := func(dev, file, text string) {
		dir := filepath.Join(root, dev)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("BAT0", "type", "Battery\n")
	write("BAT0", "capacity", "55\n")
	write("AC", "type", "Mains\n")
	write("AC", "online", "0\n")
	got, err := readSysfs(root)
	if err != nil || !got.OnBattery || got.Percent != 55 {
		t.Errorf("on battery = %+v, %v", got, err)
	}
	write("AC", "online", "1\n")
	if got, _ = readSysfs(root); got.OnBattery {
		t.Errorf("plugged in reported as battery: %+v", got)
	}
}

// fake machine: a clock, fake processes and recorded commands.
type fake struct {
	m        *Manager
	now      time.Time
	alive    map[int]bool
	spawned  int
	killed   []int
	ran      [][]string
	started  [][]string
	stopped  int
	power    PowerState
	exitedCh chan struct{}
	failRun  string
}

func newFake(t *testing.T, platform Platform) *fake {
	f := &fake{now: time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC), alive: map[int]bool{4242: true}, power: PowerState{Percent: 80}}
	f.m = &Manager{
		Dir: t.TempDir(), Platform: platform, Interval: time.Second,
		Now:   func() time.Time { return f.now },
		Alive: func(pid int) bool { return f.alive[pid] },
		Has:   has("systemd-inhibit"),
		Output: func(_ context.Context, argv []string) ([]byte, error) {
			return []byte("Current AC Power Setting Index: 0x00000001\nCurrent DC Power Setting Index: 0x00000001\n"), nil
		},
		Run: func(_ context.Context, argv []string) error {
			f.ran = append(f.ran, argv)
			if f.failRun != "" && argv[0] == f.failRun {
				return errors.New("password required")
			}
			return nil
		},
		Start: func(_ context.Context, argv []string) (func(), <-chan struct{}, error) {
			f.started = append(f.started, argv)
			f.exitedCh = make(chan struct{})
			return func() { f.stopped++ }, f.exitedCh, nil
		},
		Spawn:        func() (int, error) { f.spawned++; f.alive[4242] = true; return 4242, nil },
		Kill:         func(pid int) error { f.killed = append(f.killed, pid); f.alive[pid] = false; return nil },
		Power:        func(context.Context) (PowerState, error) { return f.power, nil },
		Self:         func() int { return 4242 },
		SetExecState: func(uint32) error { return nil },
	}
	return f
}

func cfg(targets ...Target) Config { return Config{Targets: targets, Power: PowerAny} }

func TestAcquireTickReleaseLifecycle(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	m := f.m
	if err := m.Acquire(ctx, Owner{Name: "session:a"}, cfg(TargetIdle)); err != nil {
		t.Fatal(err)
	}
	if err := m.Acquire(ctx, Owner{Name: "session:b"}, cfg(TargetIdle)); err != nil {
		t.Fatal(err)
	}
	if f.spawned != 1 {
		t.Errorf("holder spawned %d times, want 1 (owners share one holder)", f.spawned)
	}
	h := &holder{m: m}
	if done, err := h.tick(ctx); done || err != nil {
		t.Fatalf("tick = %v, %v", done, err)
	}
	if len(f.started) != 1 {
		t.Fatalf("inhibitors started = %d, want 1", len(f.started))
	}
	st, _ := m.Status(ctx)
	if !st.Held || len(st.Owners) != 2 {
		t.Errorf("status = %+v", st)
	}
	if err := m.Release(ctx, "session:a"); err != nil {
		t.Fatal(err)
	}
	if st, _ = m.Status(ctx); !st.Held || len(st.Owners) != 1 {
		t.Errorf("one owner remaining must keep the hold: %+v", st)
	}
	if err := m.Release(ctx, "session:b"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.killed, []int{4242}) {
		t.Errorf("holder killed = %v after last release", f.killed)
	}
	if _, err := os.Stat(m.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("state directory remains after last release: %v", err)
	}
}

func TestOwnerWithDeadPIDExpiresAndHolderReleases(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	f.alive[99] = true
	if err := f.m.Acquire(ctx, Owner{Name: "run:1", PID: 99}, cfg(TargetIdle)); err != nil {
		t.Fatal(err)
	}
	h := &holder{m: f.m}
	if done, _ := h.tick(ctx); done {
		t.Fatal("holder exited with a live owner")
	}
	f.alive[99] = false
	done, err := h.tick(ctx)
	if !done || err != nil {
		t.Fatalf("tick after owner death = %v, %v", done, err)
	}
	if f.stopped != 1 {
		t.Errorf("inhibitor stopped %d times, want 1", f.stopped)
	}
}

func TestTimeoutAndUntilRelease(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	c := cfg(TargetIdle)
	c.Timeout = time.Hour
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, c); err != nil {
		t.Fatal(err)
	}
	h := &holder{m: f.m}
	h.tick(ctx)
	st, _ := f.m.Status(ctx)
	if want := f.now.Add(time.Hour); !st.Until.Equal(want) {
		t.Errorf("until = %v, want %v", st.Until, want)
	}
	f.now = f.now.Add(61 * time.Minute)
	if done, err := h.tick(ctx); !done || err != nil {
		t.Fatalf("timeout tick = %v, %v", done, err)
	}

	f2 := newFake(t, PlatformLinux)
	until := f2.now.Add(time.Minute)
	if err := f2.m.Acquire(ctx, Owner{Name: "manual", Until: until}, cfg(TargetIdle)); err != nil {
		t.Fatal(err)
	}
	h2 := &holder{m: f2.m}
	h2.tick(ctx)
	f2.now = until
	if done, _ := h2.tick(ctx); !done {
		t.Error("--for duration did not release the hold")
	}
}

func TestPowerConditionAndBatteryFloor(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	c := cfg(TargetIdle)
	c.Power = PowerAC
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, c); err != nil {
		t.Fatal(err)
	}
	h := &holder{m: f.m}
	h.tick(ctx)
	f.power = PowerState{OnBattery: true, Percent: 50}
	h.tick(ctx)
	st, _ := f.m.Status(ctx)
	if st.Held || st.Paused != "on battery" || !st.OnBattery {
		t.Errorf("ac-only on battery: %+v", st)
	}
	f.power = PowerState{Percent: 50}
	h.tick(ctx)
	if st, _ = f.m.Status(ctx); !st.Held {
		t.Errorf("not held again after plugging in: %+v", st)
	}

	f2 := newFake(t, PlatformLinux)
	c2 := cfg(TargetIdle)
	c2.BatteryFloor = 20
	f2.m.Acquire(ctx, Owner{Name: "manual"}, c2)
	h2 := &holder{m: f2.m}
	f2.power = PowerState{OnBattery: true, Percent: 25}
	h2.tick(ctx)
	if st, _ := f2.m.Status(ctx); !st.Held {
		t.Errorf("above floor must hold: %+v", st)
	}
	f2.power = PowerState{OnBattery: true, Percent: 15}
	h2.tick(ctx)
	if st, _ := f2.m.Status(ctx); st.Held || st.Paused != "battery below floor" {
		t.Errorf("below floor: %+v", st)
	}
}

func TestLingerKeepsHoldAfterLastOwner(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	c := cfg(TargetIdle)
	c.Linger = time.Minute
	f.m.Acquire(ctx, Owner{Name: "a"}, c)
	h := &holder{m: f.m}
	h.tick(ctx)
	if err := f.m.Release(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if len(f.killed) != 0 {
		t.Fatal("release with linger killed the holder")
	}
	f.now = f.now.Add(30 * time.Second)
	if done, _ := h.tick(ctx); done {
		t.Error("holder left before linger ended")
	}
	f.now = f.now.Add(31 * time.Second)
	if done, _ := h.tick(ctx); !done {
		t.Error("holder stayed after linger ended")
	}
}

func TestCrashedInhibitorIsRestarted(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	f.m.Acquire(ctx, Owner{Name: "a"}, cfg(TargetIdle))
	h := &holder{m: f.m}
	h.tick(ctx)
	close(f.exitedCh)
	h.tick(ctx)
	if len(f.started) != 2 {
		t.Errorf("inhibitor starts = %d, want a restart", len(f.started))
	}
}

func TestStaleHolderIsReplacedAndNotKilled(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformLinux)
	f.m.Acquire(ctx, Owner{Name: "a"}, cfg(TargetIdle))
	f.now = f.now.Add(time.Minute) // heartbeat long gone: pid may belong to someone else now
	if err := f.m.Release(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if len(f.killed) != 0 {
		t.Errorf("killed %v: a silent holder's pid may have been reused", f.killed)
	}
	f.m.Acquire(ctx, Owner{Name: "a"}, cfg(TargetIdle))
	f.now = f.now.Add(time.Minute)
	f.m.Acquire(ctx, Owner{Name: "b"}, cfg(TargetIdle))
	if f.spawned != 3 {
		t.Errorf("spawned = %d, want a new holder when the heartbeat is stale", f.spawned)
	}
}

func TestAcquireWithoutTargetsFails(t *testing.T) {
	f := newFake(t, PlatformLinux)
	if err := f.m.Acquire(t.Context(), Owner{Name: "a"}, Config{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestHoldExitsOnCancelAndStopsInhibitor(t *testing.T) {
	f := newFake(t, PlatformLinux)
	f.m.Interval = time.Millisecond
	f.m.Acquire(t.Context(), Owner{Name: "a"}, cfg(TargetIdle))
	ctx, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	go func() { errc <- f.m.Hold(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if f.stopped == 0 {
		t.Error("inhibitor not released when the holder was cancelled")
	}
}

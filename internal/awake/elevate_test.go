package awake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestFailedUndoKeepsPendingRestore(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformDarwin)
	legacyMacLid(t, f, "0")
	f.failRun = "sudo"
	if err := f.m.Off(ctx); err == nil || !strings.Contains(err.Error(), "ax awake off again") {
		t.Fatalf("off error = %v", err)
	}
	st, _ := f.m.Status(ctx)
	if len(st.Pending) != 1 {
		t.Errorf("pending = %v, want the undo command", st.Pending)
	}
	f.failRun = ""
	if err := f.m.Off(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsLidRestoresPreviousValues(t *testing.T) {
	ctx := t.Context()
	f := newFake(t, PlatformWindows)
	const a, b = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b"
	active := a
	values := map[string][2]string{a: {"1", "2"}, b: {"3", "4"}}
	f.m.Output = func(_ context.Context, argv []string) ([]byte, error) {
		if argv[1] == "/getactivescheme" {
			return []byte("Power plan: " + active), nil
		}
		v := values[argv[2]]
		return []byte(fmt.Sprintf("AC: 0x%s DC: 0x%s", v[0], v[1])), nil
	}
	failDC := true
	f.m.Run = func(_ context.Context, argv []string) error {
		if argv[1] == "/setactive" {
			if argv[2] != "SCHEME_CURRENT" {
				t.Fatalf("switched active plan: %v", argv)
			}
			return nil
		}
		v := values[argv[2]]
		index := 0
		if argv[1] == "/setdcvalueindex" {
			if failDC {
				failDC = false
				return fmt.Errorf("fixture DC failure")
			}
			index = 1
		}
		v[index] = argv[5]
		values[argv[2]] = v
		return nil
	}
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, elevated(TargetLid)); err == nil {
		t.Fatal("expected partial apply")
	}
	if st, _ := f.m.Status(ctx); st.Held || len(st.Pending) == 0 {
		t.Fatalf("partial apply status %+v", st)
	}
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, elevated(TargetLid)); err != nil {
		t.Fatal(err)
	}
	if values[a] != [2]string{"0", "0"} {
		t.Fatal(values)
	}
	active = b
	h := holder{m: f.m}
	if _, err := h.tick(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.m.Status(ctx); st.Held || slices.Contains(st.Targets, TargetLid) {
		t.Fatalf("lid appears held on another plan: %+v", st)
	}
	if err := f.m.Off(ctx); err != nil {
		t.Fatal(err)
	}
	if active != b || values[a] != [2]string{"1", "2"} || values[b] != [2]string{"3", "4"} {
		t.Errorf("active %s, values %v", active, values)
	}
	active = a
	if err := f.m.Acquire(ctx, Owner{Name: "manual"}, elevated(TargetLid)); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Acquire(ctx, Owner{Name: "hook"}, cfg(TargetIdle)); err != nil {
		t.Fatal(err)
	}
	failDC = true
	if err := f.m.Release(ctx, "manual"); err == nil {
		t.Fatal("expected partial restore")
	}
	if st, _ := f.m.Status(ctx); len(st.Owners) != 1 || st.Owners[0].Name != "hook" || len(st.Pending) == 0 {
		t.Fatalf("release lost state: %+v", st)
	}
	if _, err := h.tick(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.m.Status(ctx); len(st.Pending) > 0 || !slices.Equal(st.Targets, []Target{TargetIdle}) || values[a] != [2]string{"1", "2"} {
		t.Fatalf("restore retry: %+v, %v", st, values)
	}

}

func TestLidWithoutElevationReportedUnsupported(t *testing.T) {
	f := newFake(t, PlatformDarwin)
	if err := f.m.Acquire(t.Context(), Owner{Name: "manual"}, cfg(TargetIdle, TargetLid)); err != nil {
		t.Fatal(err)
	}
	st, _ := f.m.Status(t.Context())
	if !slices.Equal(st.Unsupported, []Target{TargetLid}) || len(st.Notes) != 1 || len(f.ran) != 0 {
		t.Errorf("status = %+v ran = %v", st, f.ran)
	}
}

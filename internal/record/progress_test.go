package record

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestParseStepState(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    StepState
		wantErr string
	}{
		{"done", StepDone, ""},
		{" Running ", StepRunning, ""},
		{"finished", "", "pending, running, done, failed, skipped"},
	} {
		got, err := ParseStepState(tc.in)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%q: error %v does not list %q", tc.in, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v", tc.in, got, err)
		}
	}
}

func TestRecordStepAndRemaining(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	ctx := context.Background()
	order := []string{"root", "builder-1", "reviewer-1"}
	if err := store.Save(ctx, Run{ID: "r1", Status: StatusExported}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	steps := []struct {
		id      string
		state   StepState
		session string
	}{{"root", StepDone, "s0"}, {"builder-1", StepRunning, "s1"}, {"builder-1", StepFailed, ""}}
	for _, s := range steps {
		if err := store.RecordStep(ctx, "r1", s.id, s.state, s.session, order, now); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := store.Read()
	r, _ := st.Find("r1")
	if got := strings.Join(r.Remaining(order), ","); got != "builder-1,reviewer-1" {
		t.Fatalf("remaining %s", got)
	}
	if got := strings.Join(r.Continuable(order), ","); got != "builder-1" || r.Progress["builder-1"].State != StepFailed {
		t.Fatalf("a failed step keeps its session for continuation: %s %+v", got, r.Progress)
	}
	if err := store.RecordStep(ctx, "r1", "nope", StepDone, "", order, now); err == nil || !strings.Contains(err.Error(), "builder-1") {
		t.Fatalf("unknown assignment must list the valid ones: %v", err)
	}
	for _, id := range []string{"builder-1", "reviewer-1"} {
		if err := store.RecordStep(ctx, "r1", id, StepDone, "", order, now); err != nil {
			t.Fatal(err)
		}
	}
	st, _ = store.Read()
	if r, _ = st.Find("r1"); r.Status != "completed" {
		t.Fatalf("all done must complete an exported run, status %q", r.Status)
	}
}

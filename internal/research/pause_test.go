package research

import (
	"testing"
	"time"
)

func TestEnginePauseDoublesToADayAndClears(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := CheckPause("eng", now); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour, 24 * time.Hour}
	for i, d := range want {
		p, err := RecordRefusal("eng", "HTTP 429", now)
		if err != nil || !p.Until.Equal(now.Add(d)) {
			t.Fatalf("refusal %d: %v %v", i, p, err)
		}
	}
	if err := CheckPause("eng", now.Add(23*time.Hour)); err == nil {
		t.Fatal("pause ended early")
	}
	if err := CheckPause("eng", now.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	ClearPause("eng")
	if p, _ := RecordRefusal("eng", "HTTP 403", now); !p.Until.Equal(now.Add(time.Hour)) {
		t.Fatal(p)
	}
}

package account

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

func windows(used float64) []usage.Window {
	return []usage.Window{
		{Label: usage.LabelFiveHour, Minutes: 300, Used: used, Resets: at(5000)},
		{Label: usage.LabelWeekly, Minutes: 10080, Used: used / 2, Resets: at(9000)},
		{Label: "Opus", Minutes: 10080, Used: 1, Resets: at(9000)},
		{Label: usage.LabelWeekly, Minutes: 10080, Used: 1}, // no reset time
	}
}

func TestHistoryKeepsAndDeduplicates(t *testing.T) {
	dir := t.TempDir()
	h := newHistory(dir, true)
	if err := h.record(usage.Account{Key: "anthropic/claude", Provider: "anthropic"}, "max", at(100), windows(0.5)); err != nil {
		t.Fatal(err)
	}
	if err := h.record(usage.Account{Key: "anthropic/claude", Provider: "anthropic"}, "max", at(100), windows(0.5)); err != nil {
		t.Fatal(err)
	}
	if err := h.record(usage.Account{Key: "anthropic/claude", Provider: "anthropic"}, "max", at(200), windows(0.6)); err != nil {
		t.Fatal(err)
	}
	got := newHistory(dir, true).all()
	if len(got) != 5 {
		t.Fatalf("samples = %+v", got)
	}
	if got[0].Minutes != 300 || got[0].UsedPercent != 50 || got[0].Plan != "max" || got[0].Provider != "anthropic" || !got[0].Time.Equal(at(100)) {
		t.Errorf("first sample = %+v", got[0])
	}
	if got[2].Label != "Opus" || !got[4].Time.After(got[0].Time) {
		t.Errorf("samples are not oldest first: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, usage.LimitsCacheName)); err != nil {
		t.Error(err)
	}
}

func TestHistoryWithoutCacheWritesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	h := newHistory(dir, false)
	if err := h.record(usage.Account{Key: "a", Provider: "anthropic"}, "max", at(100), windows(0.5)); err != nil {
		t.Fatal(err)
	}
	if len(h.all()) != 3 {
		t.Errorf("the reading should be held in memory: %+v", h.all())
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("UseCache=false created the cache directory")
	}
}

func TestHistoryKeepsNewest(t *testing.T) {
	h := newHistory(t.TempDir(), false) // the trimming is the same without the file
	for i := range limitsKeep/2 + 10 {
		if err := h.record(usage.Account{Key: "a", Provider: "anthropic"}, "max", at(int64(1000+i)), windows(0.1 + float64(i)*1e-5)[:2]); err != nil {
			t.Fatal(err)
		}
	}
	got := h.all()
	if len(got) != limitsKeep {
		t.Fatalf("kept %d samples, want %d", len(got), limitsKeep)
	}
	if want := at(int64(1000 + limitsKeep/2 + 9)); !got[len(got)-1].Time.Equal(want) {
		t.Errorf("newest = %v, want %v", got[len(got)-1].Time, want)
	}
	if !got[0].Time.Equal(at(1010)) {
		t.Errorf("oldest kept = %v", got[0].Time)
	}
}

func TestHistoryIgnoresUnreadableAndForeignFiles(t *testing.T) {
	tests := []struct{ name, content string }{
		{"not json", "{"},
		{"other version", `{"v":99,"claude":[{"t":"2026-11-18T00:00:00Z","minutes":300}]}`},
		{"bad rows", fmt.Sprintf(`{"v":%d,"claude":[{"minutes":300},{"t":"2026-11-18T00:00:00Z","minutes":0}]}`, limitsVersion)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, usage.LimitsCacheName), []byte(test.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := newHistory(dir, true).all(); len(got) != 0 {
				t.Errorf("samples = %+v", got)
			}
		})
	}
}

func TestHistoryMergesWithAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	first, second := newHistory(dir, true), newHistory(dir, true)
	first.load()
	second.load()
	if err := first.record(usage.Account{Key: "a", Provider: "anthropic"}, "max", at(100), windows(0.1)[:1]); err != nil {
		t.Fatal(err)
	}
	if err := second.record(usage.Account{Key: "b", Provider: "anthropic"}, "pro", at(200), windows(0.2)[:1]); err != nil {
		t.Fatal(err)
	}
	if got := newHistory(dir, true).all(); len(got) != 2 {
		t.Errorf("a write lost the other process's samples: %+v", got)
	}
}

func TestHistoryDoesNotReinsertAnOlderLocalReading(t *testing.T) {
	for _, persist := range []bool{false, true} {
		t.Run(fmt.Sprintf("persistent=%t", persist), func(t *testing.T) {
			h := newHistory(t.TempDir(), persist)
			account := usage.Account{Key: "anthropic/claude", Provider: "anthropic"}
			add := func(atTime int64, used float64) {
				t.Helper()
				if err := h.record(account, "max", at(atTime), windows(used)[:1]); err != nil {
					t.Fatal(err)
				}
			}
			add(100, 0.15)
			add(200, 0.2)
			generation := h.generation
			for range 2 {
				add(100, 0.15)
			}
			if h.generation != generation || len(h.all()) != 2 {
				t.Fatalf("older reading was reinserted: generation %d, samples %+v", h.generation, h.all())
			}
		})
	}
}

func TestVersionBumpsOnChange(t *testing.T) {
	h := newHarness(t)
	h.write(".codex/auth.json", `{"tokens":{"access_token":"`+secret+`"}}`)
	const percent = 10
	h.serve("openai", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"rate_limit":{"primary_window":{"limit_window_seconds":18000,"used_percent":%d}}}`, percent)
	})
	tracker := h.tracker()
	start := tracker.Version()
	tracker.Poll(context.Background(), at(100))
	afterFirst := tracker.Version()
	tracker.Poll(context.Background(), at(110)) // throttled
	if afterFirst == start || tracker.Version() != afterFirst {
		t.Errorf("versions %d, %d, %d", start, afterFirst, tracker.Version())
	}
	tracker.Poll(context.Background(), at(200))
	if tracker.Version() == afterFirst {
		t.Error("a later poll changed Seen but not the version")
	}
}

func TestCatalogs(t *testing.T) {
	catalogs := newHarness(t).tracker().Catalogs()
	want := provider.Catalogs()
	if len(catalogs) != len(want) || len(catalogs) == 0 || catalogs[0].Provider != "anthropic" {
		t.Errorf("catalogs = %d entries, registry has %d", len(catalogs), len(want))
	}
}

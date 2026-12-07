package usage

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestGiftedResetsMergeConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage", "resets.json")
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rows := []GiftedReset{
		{Account: "openai/work account", Window: LabelFiveHour, At: at},
		{Account: "openai/work account", Window: LabelWeekly, At: at.Add(-time.Hour)},
		{Account: "openai/home", Window: LabelFiveHour, At: at},
	}
	var wg sync.WaitGroup
	for _, row := range rows {
		wg.Go(func() {
			if err := RecordGiftedReset(t.Context(), path, row); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := ReadGiftedResets(path)
	if err != nil || len(got) != len(rows) || got[0] != rows[1] {
		t.Fatalf("saved observations %+v: %v", got, err)
	}
}

func TestGiftedResetDoesNotOverwriteDamagedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resets.json")
	original := "["
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	err := RecordGiftedReset(t.Context(), path, GiftedReset{Account: "openai/me", Window: LabelFiveHour, At: time.Now()})
	if err == nil {
		t.Fatal("record succeeded over a corrupt file")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("original file changed: %q, %v", data, err)
	}
}

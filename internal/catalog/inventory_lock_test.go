package catalog

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agenttricks/internal/filelock"
)

func TestInventorySaveHoldsTheCacheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inv.json")
	held, err := filelock.AcquireContext(context.Background(), path+".lock")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := saveInventory(ctx, path, Inventory{Fetched: time.Now()}); err == nil {
		t.Fatal("save succeeded while another process held the cache lock")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("cache was written without the lock")
	}
	held.Close()
	if err := saveInventory(context.Background(), path, Inventory{Fetched: time.Now()}); err != nil {
		t.Fatalf("save after release: %v", err)
	}
}

func TestConcurrentInventorySavesLeaveAValidCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inv.json")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inv := Inventory{Fetched: time.Now(), Models: []Model{{ID: string(rune('a' + i)), Provider: "lab"}}}
			if err := saveInventory(context.Background(), path, inv); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(path)
	var got Inventory
	if err != nil || json.Unmarshal(data, &got) != nil || len(got.Models) != 1 {
		t.Fatalf("cache is not one complete inventory: %q, %v", data, err)
	}
}

package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agenttricks/internal/ratings"
)

func TestLivePricesUpdateWithoutReopeningLogs(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	pricer, err := DefaultPricer(testNow, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	fx := newFixture(t, func(o *EngineOptions) { o.Pricer = pricer })
	original := fx.engine.Snapshot(Filter{})
	path := filepath.Join(ratings.Dir(), "prices.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	rows, err := ratings.ReadPrices("")
	if err != nil {
		t.Fatal(err)
	}
	update := price("anthropic", "claude-x", 1e6, 1e6, 0, 0, "")
	update.Date, update.Source = "2099-01-02", "https://example.test/releases"
	for i, want := range []float64{16, 32} {
		update.Input = ptr(float64(i+1) * 1e6)
		data, err := json.Marshal(append(rows, update))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".tmp", data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			t.Fatal(err)
		}
		changed, err := fx.engine.RefreshLocal(t.Context(), nil)
		if err != nil || !changed {
			t.Fatalf("refresh after replacement: %t, %v", changed, err)
		}
		s := fx.engine.Snapshot(Filter{})
		if s.Stats.Total.Cost != want || s.Prices.AsOf != update.Date || fx.plans != i+2 {
			t.Fatalf("cost=%v, prices=%+v, plan builds=%d", s.Stats.Total.Cost, s.Prices, fx.plans)
		}
		if changed, err := fx.engine.refreshPrices(); changed || err != nil {
			t.Fatalf("unchanged file invalidated prices: %t, %v", changed, err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if changed, err := fx.engine.Refresh(t.Context(), nil); err != nil || !changed {
		t.Fatalf("refresh after removal: %t, %v", changed, err)
	}
	if s := fx.engine.Snapshot(Filter{}); s.Prices != original.Prices || s.Stats.Total.Cost != original.Stats.Total.Cost {
		t.Fatalf("did not return to embedded rates: %+v", s.Prices)
	}
}

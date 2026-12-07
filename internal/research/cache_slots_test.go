package research

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Separate cache slots keep query traffic from evicting robots rules.
func TestRobotsKeysUseTheirOwnSlots(t *testing.T) {
	robots, _ := http.NewRequest(http.MethodGet, "https://example.org/robots.txt", nil)
	page, _ := http.NewRequest(http.MethodGet, "https://example.org/search?q=a", nil)
	c := sourceCache{Dir: t.TempDir()}
	rp, qp := c.path(cacheKey(robots)), c.path(cacheKey(page))
	if !strings.Contains(filepath.Base(rp), "robots-") || !strings.Contains(filepath.Base(qp), "query-") {
		t.Fatalf("paths %s %s", rp, qp)
	}
}

func TestStalePendingFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, ".pending-old"), filepath.Join(dir, ".pending-new")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, time.Now(), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	removeStalePending(dir)
	if _, err := os.Stat(old); err == nil {
		t.Error("stale file kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("fresh file removed")
	}
}

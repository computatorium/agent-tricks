package refresh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/ratings"
	"agenttricks/internal/testenv"
)

// TestMain confines the tests to a temporary directory.
func TestMain(m *testing.M) { testenv.Main(m) }

func TestCacheSeedingIsAtomicAndNeedsNoCheckout(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	path, err := seedCacheFile("scores.json", ratings.EmbeddedScores())
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(ratings.EmbeddedScores()) {
		t.Fatalf("seed = %d bytes, %v", len(got), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".refresh-") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
	// An existing cache is never overwritten by seeding.
	if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := seedCacheFile("scores.json", ratings.EmbeddedScores()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "mine" {
		t.Errorf("seeding replaced an existing cache: %q", got)
	}
	// A failed atomic write leaves the old file alone.
	if err := writeFileAtomic(filepath.Join(path, "nested", "x"), []byte("x")); err == nil {
		t.Error("expected an error writing under a file")
	}
	if got, _ := os.ReadFile(path); string(got) != "mine" {
		t.Errorf("file changed: %q", got)
	}
}

func TestRunRejectsUnknownCommands(t *testing.T) {
	if err := Run([]string{"nope"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("Run = %v", err)
	}
}

func TestSourceSizeLimit(t *testing.T) {
	for _, size := range []int{0, 12, 13, 100} {
		data, err := readSource(strings.NewReader(strings.Repeat("x", size)), 12)
		if size > 12 && (err == nil || data != nil) || size <= 12 && (err != nil || len(data) != size) {
			t.Fatalf("%d bytes returned %d, %v", size, len(data), err)
		}
	}
}

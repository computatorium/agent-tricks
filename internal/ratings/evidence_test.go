package ratings

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/settings"
)

func writeCache(t *testing.T, name, body string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("AX_CACHE_DIR"), "evidence")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCacheNeverHidesNewerOrWiderBuiltInData(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	builtin, err := ReadPrices("")
	if err != nil || len(builtin) < 100 {
		t.Fatalf("built-in prices: %d rows, %v", len(builtin), err)
	}
	// One newer row does not cover the embedded model set: ignored.
	writeCache(t, "prices.json", `[{"provider":"acme","id":"acme-1","source":"https://example.com","as_of":"2099-01-05","input_usd_per_million":1,"output_usd_per_million":2,"cache_read_usd_per_million":null,"cache_write_usd_per_million":null}]`)
	if got, _ := ReadPrices(""); len(got) != len(builtin) {
		t.Fatalf("a one-row cache hid built-in data: %d rows", len(got))
	}
	for _, tc := range []struct {
		name, date string
		want       bool
	}{
		{"outdated", "2000-01-01", false},
		{"same day correction", "", true},
		{"newer", "2099-01-01", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := append([]Price(nil), builtin...)
			for i := range candidate {
				if tc.date != "" {
					candidate[i].Date = tc.date
				}
			}
			candidate[0].Name = "Corrected name"
			raw, err := json.Marshal(candidate)
			if err != nil {
				t.Fatal(err)
			}
			writeCache(t, "prices.json", string(raw))
			got, err := ReadPrices("")
			if err != nil || len(got) != len(builtin) || (got[0].Name == candidate[0].Name) != tc.want {
				t.Fatalf("accepted %s = %v, %v", tc.name, !tc.want, err)
			}
		})
	}
}

func TestDamagedCacheIsReportedAndFallsBack(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	builtin, _ := ReadPrices("")
	writeCache(t, "prices.json", "{broken")
	r, w, _ := os.Pipe()
	saved := os.Stderr
	os.Stderr = w
	got, err := ReadPrices("")
	w.Close()
	os.Stderr = saved
	out, _ := io.ReadAll(r)
	if err != nil || len(got) != len(builtin) {
		t.Fatalf("fallback failed: %d rows, %v", len(got), err)
	}
	if !strings.Contains(string(out), "damaged") {
		t.Fatalf("no notice on stderr: %q", out)
	}
}

func TestStaleNoticeFollowsTheClockAndSetting(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	f, err := CheckFreshness(time.Now(), 24*time.Hour)
	if err != nil || f.AsOf.IsZero() {
		t.Fatalf("freshness = %+v, %v", f, err)
	}
	if got := StaleNotice(f.AsOf.Add(48*time.Hour), 720*time.Hour); got != "" {
		t.Errorf("fresh data produced notice %q", got)
	}
	got := StaleNotice(f.AsOf.Add(900*24*time.Hour), 720*time.Hour)
	if !strings.Contains(got, "900 days") || !strings.Contains(got, "models.stale_after") {
		t.Errorf("stale notice = %q", got)
	}
	if StaleNotice(f.AsOf.Add(900*24*time.Hour), 0) != "" {
		t.Error("a zero stale_after must disable the warning")
	}
}

func TestMissingEvidenceFileIsWrapped(t *testing.T) {
	_, err := ReadPrices(filepath.Join(t.TempDir(), "none.json"))
	if err == nil || !strings.Contains(err.Error(), "read prices") {
		t.Fatalf("err = %v", err)
	}
}

func TestStaleAfterDefaultMatchesRegistry(t *testing.T) {
	if got := settings.Default().OptionDuration("models.stale_after"); got != DefaultStaleAfter {
		t.Fatalf("registry default %v differs from DefaultStaleAfter %v", got, DefaultStaleAfter)
	}
}

func TestRunSendsStaleNoticeToStandardErrorAndHonoursSetting(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	var out, notices strings.Builder
	if err := Run([]string{"scores", "--json"}, &out, &notices, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notices.String(), "models.stale_after") || strings.Contains(out.String(), "models.stale_after") {
		t.Fatalf("notice on stderr %q, on stdout %q", notices.String(), out.String())
	}
	var parsed any
	if err := json.Unmarshal([]byte(out.String()), &parsed); err != nil {
		t.Fatalf("stdout is not clean JSON: %v", err)
	}
	notices.Reset()
	if err := Run([]string{"scores"}, &out, &notices, 0); err != nil || notices.Len() != 0 {
		t.Fatalf("0s must turn the notice off: %q, %v", notices.String(), err)
	}
}

func TestScanNewestAsOfMatchesDecodedDates(t *testing.T) {
	scores, err := parseScores(builtins)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := scanNewestAsOf(builtins), newestOf(scores, func(s Score) string { return s.Date }); !got.Equal(want) || got.IsZero() {
		t.Errorf("scores: scan found %v, decoding found %v", got, want)
	}
	prices, err := parsePrices(publishedPrices)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := scanNewestAsOf(publishedPrices), newestOf(prices, func(p Price) string { return p.Date }); !got.Equal(want) || got.IsZero() {
		t.Errorf("prices: scan found %v, decoding found %v", got, want)
	}
}

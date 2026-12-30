package ratings

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"agenttricks/internal/dirs"
	"agenttricks/internal/ui"
)

// Dir is where refreshed evidence lives: AX_CACHE_DIR/evidence, else the user
// cache directory's ax/evidence. A file there is used instead of the copy
// built into the binary when it is at least as recent and passes the dataset's
// coverage check. It returns "" when no cache directory can be found.
func Dir() string {
	dir, err := dirs.CacheOf(dirs.Evidence)
	if err != nil {
		return ""
	}
	return dir
}

// readRefreshed returns the cached copy of an evidence file only when it is
// valid, at least as recent as the embedded copy and passes the coverage check.
// An unusable cache is reported once on standard error. A missing cache is silent.
func readRefreshed[T any](name string, parse func([]byte) ([]T, error), embedded []byte, date func(T) string, accept func([]T, []T) ([]T, string)) ([]T, bool) {
	dir := Dir()
	if dir == "" {
		return nil, false
	}
	path := filepath.Join(dir, name)
	data, err := readLimited(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			warnCache(path, "cannot be read: "+err.Error())
		}
		return nil, false
	}
	rows, why := acceptedSnapshot(data, parse, embedded, date, accept)
	if why != "" {
		warnCache(path, why)
		return nil, false
	}
	return rows, true
}

func acceptedSnapshot[T any](data []byte, parse func([]byte) ([]T, error), embedded []byte, date func(T) string, accept func([]T, []T) ([]T, string)) ([]T, string) {
	rows, err := parse(data)
	if err != nil {
		return nil, "is damaged (" + err.Error() + ")"
	}
	if len(rows) == 0 {
		return nil, "has no rows"
	}
	base, err := parse(embedded)
	if err != nil {
		return rows, ""
	}
	cacheDate, baseDate := newestOf(rows, date), newestOf(base, date)
	// Feeds publish a calendar date. Same-day corrections must be usable
	// without assigning them a fictitious future date.
	if cacheDate.Before(baseDate) {
		return nil, "predates the built-in data (" + cacheDate.Format(time.DateOnly) + " vs " + baseDate.Format(time.DateOnly) + ")"
	}
	return accept(rows, base)
}

// ValidateRefresh checks the replacement under the same rules as the cache reader.
func ValidateRefresh(name, path, candidate string) error {
	data, err := readLimited(candidate)
	if err != nil {
		return err
	}
	var why string
	switch name {
	case "prices.json":
		_, why = acceptedSnapshot(data, parsePrices, publishedPrices, func(p Price) string { return p.Date }, mergeRefreshedPrices)
	case "scores.json":
		_, why = acceptedSnapshot(data, parseScores, builtins, func(s Score) string { return s.Date }, acceptScores)
	default:
		return fmt.Errorf("unknown evidence file %q", name)
	}
	if why != "" {
		return fmt.Errorf("replacement %s %s", name, why)
	}
	current, err := readLimited(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if scanNewestAsOf(data).Before(scanNewestAsOf(current)) {
		return fmt.Errorf("replacement %s predates the current cache", name)
	}
	return nil
}

func newestOf[T any](rows []T, date func(T) string) time.Time {
	dates := make([]string, len(rows))
	for i, r := range rows {
		dates[i] = date(r)
	}
	return newestDate(dates)
}

var (
	warnedMu sync.Mutex
	warned   = map[string]bool{}
)

// warnCache says once per process why a cache file is being ignored.
func warnCache(path, why string) {
	warnedMu.Lock()
	defer warnedMu.Unlock()
	if warned[path+why] {
		return
	}
	warned[path+why] = true
	newPrinter(os.Stderr).Status(ui.StateWarn, fmt.Sprintf("ignoring cached evidence %s: it %s; using the built-in data", path, why))
}

// Freshness is how old the evidence in use is.
type Freshness struct {
	AsOf  time.Time     `json:"as_of"`
	Age   time.Duration `json:"age"`
	Stale bool          `json:"stale"`
}

// CheckFreshness dates the evidence by its older dataset: each of prices and
// scores is dated by its newest as_of, and the evidence is only as fresh as the
// staler of the two. It compares that age with after (models.stale_after).
// It reads the dates without decoding either dataset: the built-in copies are
// scanned for their as_of fields, and only a refreshed copy in the cache
// directory, which has to be validated to be trusted, goes through the reader.
func CheckFreshness(now time.Time, after time.Duration) (Freshness, error) {
	prices, err := datasetDate("prices.json", publishedPrices, func() (time.Time, error) {
		rows, err := ReadPrices("")
		return newestOf(rows, func(p Price) string { return p.Date }), err
	})
	if err != nil {
		return Freshness{}, err
	}
	scores, err := datasetDate("scores.json", builtins, func() (time.Time, error) {
		rows, err := Read("")
		return newestOf(rows, func(s Score) string { return s.Date }), err
	})
	if err != nil {
		return Freshness{}, err
	}
	asOf := prices
	if scores.Before(asOf) {
		asOf = scores
	}
	age := now.Sub(asOf)
	return Freshness{AsOf: asOf, Age: age, Stale: after > 0 && age > after}, nil
}

// datasetDate is the newest as_of of the dataset in use. Without a cache file
// that is the built-in copy, dated by a scan; with one, full reads decide
// which copy is in use.
func datasetDate(name string, embedded []byte, full func() (time.Time, error)) (time.Time, error) {
	if dir := Dir(); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return full()
		}
	}
	return scanNewestAsOf(embedded), nil
}

var asOfField = []byte(`"as_of"`)

// scanNewestAsOf finds the newest "as_of": "YYYY-MM-DD" value in a JSON
// document by scanning the bytes, with no decoding. The datasets are validated
// when they are read for use and on every refresh; this only dates them.
func scanNewestAsOf(data []byte) time.Time {
	var newest time.Time
	for rest := data; ; {
		i := bytes.Index(rest, asOfField)
		if i < 0 {
			return newest
		}
		rest = rest[i+len(asOfField):]
		j := bytes.IndexByte(rest, '"')
		if j < 0 || j+1+len(time.DateOnly) > len(rest) {
			return newest
		}
		if t, err := time.Parse(time.DateOnly, string(rest[j+1:j+1+len(time.DateOnly)])); err == nil && t.After(newest) {
			newest = t
		}
	}
}

func newestDate(dates []string) time.Time {
	var newest time.Time
	for _, date := range dates {
		if t, err := time.Parse(time.DateOnly, date); err == nil && t.After(newest) {
			newest = t
		}
	}
	return newest
}

// StaleNotice returns one line to show when the evidence is older than the
// models.stale_after setting, or "" when it is fresh or its age is unknown.
func StaleNotice(now time.Time, after time.Duration) string {
	f, err := CheckFreshness(now, after)
	if err != nil || !f.Stale {
		return ""
	}
	return "model data is from " + f.AsOf.Format(time.DateOnly) + " (" + days(f.Age) + " old, over models.stale_after); update it with ax models refresh --evidence prices and ax models refresh --evidence scores"
}

func days(d time.Duration) string {
	n := int(d.Hours() / 24)
	if n == 1 {
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}

// DefaultStaleAfter mirrors the registry default of models.stale_after (a test
// in internal/settings keeps them equal); ratings cannot import settings.
const DefaultStaleAfter = 720 * time.Hour

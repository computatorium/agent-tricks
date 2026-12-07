package research

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"agenttricks/internal/filelock"
)

type schedule struct {
	Next, Retry time.Time
	Mwmbl       mwmblQuota
}
type sourcePause struct{ until time.Time }

func (p sourcePause) Error() string {
	return "source requested a pause until " + p.until.UTC().Format(time.RFC3339)
}

type originGate struct {
	token    chan struct{}
	schedule schedule
}

var originGates sync.Map

// originDelay is the spacing a table row asks for the host, or a short default.
func originDelay(host string) time.Duration {
	if gap := hostSpacing(host); gap > 0 {
		return gap
	}
	return 300 * time.Millisecond
}

// lockOrigin serializes requests to one origin inside this process and, when a
// cache directory exists, across processes. A cross-process lock that cannot be
// taken is an error: carrying on would silently drop the politeness the lock
// exists for. Only a platform with no file locking at all falls back to the
// in-process gate, and ax help sources says so.
func (p *sourceTransport) lockOrigin(ctx context.Context, origin string) (*schedule, func(), error) {
	v, _ := originGates.LoadOrStore(origin, &originGate{token: make(chan struct{}, 1)})
	g := v.(*originGate)
	select {
	case g.token <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	unlock := func() { <-g.token }
	if p.cache.Dir == "" {
		return &g.schedule, unlock, nil
	}
	base := filepath.Join(p.cache.Dir, "origin-"+originKey(origin))
	lock, err := filelock.AcquireContext(ctx, base+".lock")
	if errors.Is(err, errors.ErrUnsupported) {
		return &g.schedule, unlock, nil
	}
	if err != nil {
		unlock()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, fmt.Errorf("lock %s for cross-process pacing: %w", origin, err)
	}
	g.loadSchedule(base + ".json")
	return &g.schedule, func() {
		if data, err := json.Marshal(g.schedule); err != nil {
			reportCacheError(ctx, origin, err)
		} else {
			reportCacheError(ctx, origin, atomicCacheFile(p.cache.Dir, base+".json", data))
		}
		lock.Close()
		unlock()
	}, nil
}

func originKey(origin string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(origin))) }

// loadSchedule merges the schedule another process saved into the gate's.
func (g *originGate) loadSchedule(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // no schedule saved yet
	}
	var old schedule
	if json.Unmarshal(data, &old) != nil {
		return // a damaged schedule is replaced when released
	}
	// A file written before the cap existed may hold a date decades away.
	limit := time.Now().Add(maxRetryWait)
	old.Next, old.Retry = minTime(old.Next, limit), minTime(old.Retry, limit)
	g.schedule.Mwmbl.merge(old.Mwmbl)
	if old.Next.After(g.schedule.Next) {
		g.schedule.Next = old.Next
	}
	if old.Retry.After(g.schedule.Retry) {
		g.schedule.Retry = old.Retry
	}
}

func pauseUntil(ctx context.Context, t time.Time) error {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err()
	}
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(t) {
		return sourcePause{t}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// maxRetryWait caps how long one Retry-After or rate-limit reset can hold an
// origin back, and maxCrawlDelay caps a robots.txt Crawl-delay. The values are
// persisted, so one hostile or broken header would otherwise block an origin for
// decades.
const (
	robotsMemo    = 5 * time.Minute
	maxRetryWait  = 24 * time.Hour
	maxCrawlDelay = time.Minute
)

func retryTime(headers http.Header, status int, now time.Time) time.Time {
	until := rawRetryTime(headers, status, now)
	if limit := now.Add(maxRetryWait); until.After(limit) {
		return limit
	}
	return until
}

func rawRetryTime(headers http.Header, status int, now time.Time) time.Time {
	raw := headers.Get("Retry-After")
	exhausted := headers.Get("X-RateLimit-Remaining") == "0"
	if status != 429 && status != 503 && !(status == 403 && (raw != "" || exhausted)) && !(status == 200 && exhausted) && !(status >= 300 && status < 400 && raw != "") {
		return time.Time{}
	}
	if sec, err := strconv.ParseUint(raw, 10, 32); err == nil {
		return now.Add(time.Duration(min(sec, uint64(maxRetryWait/time.Second))) * time.Second)
	}
	if day, err := http.ParseTime(raw); err == nil && day.After(now) {
		return day
	}
	if reset, err := strconv.ParseInt(headers.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		switch {
		case reset > now.Unix(): // GitHub supplies an epoch timestamp.
			return time.Unix(reset, 0)
		case reset > 0 && reset <= 24*60*60: // OpenAlex supplies seconds until reset.
			return now.Add(time.Duration(reset) * time.Second)
		}
	}
	return now.Add(time.Minute)
}

func minTime(a, b time.Time) time.Time {
	if a.After(b) {
		return b
	}
	return a
}

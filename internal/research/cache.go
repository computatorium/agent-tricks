package research

import (
	"agenttricks/internal/dirs"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The cache covers public indexes and robots rules. Briefs hold the original passages the user selected.
const maxCacheBody = 512 << 10

type sourceCache struct{ Dir string }
type cacheEntry struct {
	Key         string
	At, Until   time.Time
	Media       string
	Body        []byte
	CanUseStale bool
}

func publicCache() sourceCache {
	dir, err := dirs.CacheOf(dirs.Research)
	if err != nil {
		return sourceCache{}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return sourceCache{}
	}
	sweepPending.Do(func() { removeStalePending(dir) })
	return sourceCache{dir}
}

var sweepPending sync.Once

// removeStalePending deletes temporary files that a crashed ax left behind.
func removeStalePending(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return // the cache is best effort; a directory we cannot list is not worth a failure
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".pending-") {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(dir, entry.Name())) // another process may have removed it first
		}
	}
}

func cacheKey(req *http.Request) string {
	h := sha256.New()
	fmt.Fprintln(h, req.Method, req.URL.String())
	_ = req.Header.Write(h) // hashing into memory cannot fail
	sum := fmt.Sprintf("%x", h.Sum(nil))
	if req.URL.Path == "/robots.txt" {
		return robotsPrefix + sum // robots rules get their own slots, so queries cannot evict them
	}
	return sum
}

// robotsPrefix is not a hex digit, so robots keys never share a slot with queries.
const robotsPrefix = "r"

// A fixed number of slots bounds disk usage even when every query differs.
func (c sourceCache) path(key string) string {
	if strings.HasPrefix(key, robotsPrefix) {
		return filepath.Join(c.Dir, "robots-"+key[1:3]+".json")
	}
	return filepath.Join(c.Dir, "query-"+key[:2]+".json")
}
func (c sourceCache) read(key string) cacheEntry {
	if c.Dir == "" {
		return cacheEntry{}
	}
	f, err := os.Open(c.path(key))
	if err != nil {
		return cacheEntry{}
	}
	defer f.Close()
	var v cacheEntry
	if err = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&v); err != nil || v.Key != key || len(v.Body) > maxCacheBody || time.Since(v.At) > 7*24*time.Hour {
		return cacheEntry{}
	}
	return v
}

// atomicCacheFile writes data to path through a temporary file, so a reader
// never sees half a file. It returns what failed instead of dropping it.
func atomicCacheFile(dir, path string, data []byte) error {
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return fmt.Errorf("write cache: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone after the rename; nothing to report otherwise
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("write cache: %w", err)
	}
	return nil
}

// save stores a response under key when its headers allow caching. Declining
// to cache is not an error; a failed write is returned.
func (c sourceCache) save(key string, resp *http.Response, body []byte, ttl time.Duration) error {
	c.forget(key)
	if c.Dir == "" || len(body) > maxCacheBody || resp.Header.Get("Set-Cookie") != "" {
		return nil
	}
	for h := range strings.SplitSeq(strings.ToLower(resp.Header.Get("Vary")), ",") {
		h = strings.TrimSpace(h)
		if h == "*" {
			return nil
		}
	}
	stale := true
	for directive := range strings.SplitSeq(strings.ToLower(resp.Header.Get("Cache-Control")), ",") {
		key, val, _ := strings.Cut(strings.TrimSpace(directive), "=")
		switch key {
		case "no-store", "no-cache", "private":
			return nil
		case "must-revalidate", "proxy-revalidate":
			stale = false
		case "max-age", "s-maxage":
			if n, err := strconv.ParseInt(strings.Trim(val, "\""), 10, 32); err == nil {
				if n <= 0 {
					return nil
				}
				ttl = min(ttl, time.Duration(n)*time.Second)
			}
		}
	}
	now := time.Now().UTC()
	if expiry, err := http.ParseTime(resp.Header.Get("Expires")); err == nil {
		ttl = min(ttl, expiry.Sub(now))
	}
	if age, err := strconv.ParseInt(resp.Header.Get("Age"), 10, 32); err == nil && age > 0 {
		ttl -= time.Duration(age) * time.Second
	}
	if ttl <= 0 {
		return nil
	}
	v := cacheEntry{key, now, now.Add(ttl), resp.Header.Get("Content-Type"), body, stale}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode cache entry: %w", err)
	}
	return atomicCacheFile(c.Dir, c.path(key), data)
}

// reportCacheError tells the caller, through the cache notes the search
// already shows, that a result could not be cached. The search still succeeds.
func reportCacheError(ctx context.Context, host string, err error) {
	if err == nil {
		return
	}
	if notes, _ := ctx.Value(cacheContextKey{}).(*cacheNotes); notes != nil {
		notes.add(fmt.Sprintf("%s · not cached · %v", host, err), false)
	}
}
func (c sourceCache) forget(key string) {
	if c.Dir != "" && c.read(key).Key == key {
		_ = os.Remove(c.path(key))
	}
}

func (c cacheEntry) response(req *http.Request, reason string) *http.Response {
	if notes, _ := req.Context().Value(cacheContextKey{}).(*cacheNotes); notes != nil {
		notes.add(fmt.Sprintf("%s · retrieved %s UTC · %s", req.URL.Hostname(), c.At.UTC().Format("2006-01-02 15:04"), reason), true)
	}
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Request: req, Header: http.Header{"Content-Type": {c.Media}}, Body: io.NopCloser(bytes.NewReader(c.Body)), ContentLength: int64(len(c.Body))}
}

type cacheContextKey struct{}
type cacheNotes struct {
	mu        sync.Mutex
	items     []string
	fromCache bool
}

func trackCache(ctx context.Context) (context.Context, *cacheNotes) {
	n := new(cacheNotes)
	return context.WithValue(ctx, cacheContextKey{}, n), n
}
func (n *cacheNotes) add(s string, cached bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fromCache = n.fromCache || cached
	if !slices.Contains(n.items, s) {
		n.items = append(n.items, s)
	}
}

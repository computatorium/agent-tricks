package research

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Each worker owns its cache notes. A late HTTP response can finish after the
// caller returns without touching the selected results or their provenance.
func collectIndexes(parent context.Context, client *http.Client, s Search, count, target int, deadline time.Time) []indexBatch {
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	results := make([]indexBatch, len(s.Providers))
	ready := make(chan indexBatch, len(results))
	c := newCollector(s, target)
	defer c.stop()
	for i, p := range s.Providers {
		go func() {
			started := time.Now()
			announce(ctx, Progress{Source: p})
			budget := sourceBudget(p)
			own := ctx
			if len(s.Providers) > 1 {
				var stop context.CancelFunc
				own, stop = context.WithTimeout(ctx, budget)
				defer stop()
			}
			request, notes := trackCache(own)
			items, err := findProvider(request, client, p, s, count)
			for j := range items {
				items[j].Method = methodOf(p, notes.fromCache)
			}
			if err != nil && own.Err() != nil && ctx.Err() == nil {
				err = fmt.Errorf("%w", context.DeadlineExceeded)
			}
			done := Progress{Source: p, Done: true, Count: len(items), Elapsed: time.Since(started)}
			if err != nil {
				done.Reason = reasonText(err, budget)
			}
			announce(ctx, done)
			ready <- indexBatch{index: i, items: items, cache: notes.items, err: err}
		}()
	}
	var cutoff error
	received := make([]bool, len(results))
wait:
	for range results {
		var b indexBatch
		if cutoff == nil {
			select {
			case b = <-ready:
			case <-c.grace():
				cutoff = errLate
			case <-ctx.Done():
				cutoff = ctx.Err()
			}
		}
		if cutoff != nil {
			// Include completed batches even when the deadline and response were ready together.
			select {
			case b = <-ready:
			default:
				break wait
			}
		}
		results[b.index], received[b.index] = c.accept(b), true
	}
	for i, ok := range received {
		if !ok {
			results[i].err = cutoff
		}
	}
	return results
}

// collector decides when a search has enough results to stop waiting for slow indexes.
type collector struct {
	s                      Search
	target, unique         int
	urls                   sourceNumbers
	indexes                map[string]bool
	query                  fuzzyQuery
	wikiPending, strongHit bool
	started, returnAt      time.Time
	timer                  *time.Timer
}

func newCollector(s Search, target int) *collector {
	return &collector{
		s: s, target: target, urls: make(sourceNumbers), indexes: make(map[string]bool),
		started:     time.Now(),
		query:       newFuzzyQuery(s.Query),
		wikiPending: s.Since == "" && s.Until == "" && slices.Contains(s.Providers, "wikipedia"),
	}
}

// accept filters one provider's batch, counts what is new, and starts the
// grace period for the remaining indexes once enough results are in.
func (c *collector) accept(b indexBatch) indexBatch {
	provider := c.s.Providers[b.index]
	if provider == "wikipedia" {
		c.wikiPending = false
	}
	index := provider
	if index == "preprints" || index == "semantic" {
		index = "openalex"
	}
	for i, v := range b.items {
		v.Title, v.Summary = excerpt(v.Title, 240), excerpt(v.Summary, 480)
		if v.Title == "" || !WebURL(v.URL) || !inDateRange(v.Date, c.s.Since, c.s.Until) {
			b.items[i] = Source{}
			continue
		}
		b.items[i] = v
		if c.s.Automatic && b.err == nil {
			if c.urls.number(v, c.unique+1) > c.unique {
				c.unique++
				c.indexes[index] = true
			}
			if provider == "wikipedia" && !c.strongHit {
				c.strongHit = matchesArticleTitle(c.query.terms, v.Title)
			}
		}
	}
	c.settle()
	return b
}

func (c *collector) settle() {
	full := c.unique >= c.target
	diverse := len(c.indexes) >= 2
	if !full && !diverse && !c.strongHit {
		return
	}
	// Give nearby responses time to improve the ranking. The longer window
	// starts at launch so it does not extend the wait by another two seconds.
	now := time.Now()
	next := now.Add(300 * time.Millisecond)
	if !(full && (c.strongHit || diverse && !c.wikiPending)) {
		if window := c.started.Add(2 * time.Second); window.After(next) {
			next = window
		}
	}
	if c.timer == nil {
		c.timer = time.NewTimer(next.Sub(now))
	} else if next.Before(c.returnAt) {
		c.timer.Reset(next.Sub(now))
	} else {
		return
	}
	c.returnAt = next
}

func (c *collector) grace() <-chan time.Time {
	if c.timer != nil {
		return c.timer.C
	}
	return nil
}

func (c *collector) stop() {
	if c.timer != nil {
		c.timer.Stop()
	}
}

func findIndexes(ctx context.Context, client *http.Client, s Search, count, target int, deadline time.Time) (Search, []Source, error) {
	results := collectIndexes(ctx, client, s, count, target, deadline)
	s.Cache = nil
	for _, b := range results {
		s.Cache = append(s.Cache, b.cache...)
	}
	slices.Sort(s.Cache)
	s.Cache = slices.Compact(s.Cache)
	if err := ctx.Err(); err != nil {
		return s, nil, err
	}
	type hit struct {
		source Source
		score  int
	}
	query := newFuzzyQuery(s.Query)
	var ranked []hit
	for i, r := range results {
		if r.err != nil {
			s.Issues = append(s.Issues, s.Providers[i]+": "+reasonText(r.err, sourceBudget(s.Providers[i])))
			continue
		}
		for rank, v := range r.items {
			if v.Title == "" {
				continue
			}
			year, _ := strconv.Atoi(strings.SplitN(v.Date, "-", 2)[0])
			// A recent paper can move a few places within an index's relevance ranking.
			boost := 0
			if year >= 2010 {
				boost = 8 + min(year-2010, 30)
			}
			score := boost - 10*rank + max(query.score(v.Title), query.score(v.Summary)/3)
			if len(s.Providers) == 1 && v.Provider == "semantic" {
				score = -rank // Preserve the engine's embedding similarity order.
			}
			ranked = append(ranked, hit{v, score})
		}
	}
	if len(s.Issues) == len(results) {
		return s, nil, fmt.Errorf("research indexes unavailable: %s", strings.Join(s.Issues, "; "))
	}
	slices.SortStableFunc(ranked, func(a, b hit) int {
		if order := cmp.Compare(b.score, a.score); order != 0 {
			return order
		}
		return cmp.Compare(b.source.Date, a.source.Date)
	})
	items := make([]Source, 0, len(ranked))
	seen := make(sourceNumbers)
	for _, h := range ranked {
		if seen.number(h.source, len(items)+1) > len(items) {
			items = append(items, h.source)
		}
	}
	return s, items, nil
}

func get(ctx context.Context, client *http.Client, endpoint string, params url.Values, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ax-research/0.1")
	req.Header.Set("Accept", accept)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	const size = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, size+1))
	if len(data) > size {
		return nil, errors.New("index response exceeds 4 MiB")
	}
	return data, err
}
